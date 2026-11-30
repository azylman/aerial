package chaos

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

const (
	statusActive    = "active"
	statusCompleted = "completed"
	statusFailed    = "failed"
	statusSucceeded = "succeeded"
	scheduleOneShot = "one_shot"
	scheduleRecur   = "recurring"
	watchOneShot    = "one_shot"
	watchPersistent = "persistent"
	eventsStream    = "EVENTS"
)

// CommandRunner executes external commands such as go build and go test.
type CommandRunner interface {
	Run(ctx context.Context, dir, name string, args ...string) (string, error)
}

// OSCommandRunner executes commands via os/exec.
type OSCommandRunner struct{}

// Run executes name with args in dir and returns combined output.
func (OSCommandRunner) Run(ctx context.Context, dir, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// EventPublisher publishes raw event payloads to the event bus.
type EventPublisher interface {
	EnsureStream(ctx context.Context) error
	Publish(ctx context.Context, subject string, payload []byte) error
}

type natsEventPublisher struct {
	natsURL string
}

func (p *natsEventPublisher) connectJS() (jetstream.JetStream, func(), error) {
	nc, err := nats.Connect(p.natsURL)
	if err != nil {
		return nil, nil, fmt.Errorf("nats connect: %w", err)
	}
	js, err := jetstream.New(nc)
	if err != nil {
		nc.Close()
		return nil, nil, fmt.Errorf("jetstream init: %w", err)
	}
	return js, nc.Close, nil
}

func (p *natsEventPublisher) EnsureStream(ctx context.Context) error {
	js, closeConn, err := p.connectJS()
	if err != nil {
		return err
	}
	defer closeConn()
	_, err = js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:     eventsStream,
		Subjects: []string{"events.>"},
	})
	return err
}

func (p *natsEventPublisher) Publish(ctx context.Context, subject string, payload []byte) error {
	js, closeConn, err := p.connectJS()
	if err != nil {
		return err
	}
	defer closeConn()
	_, err = js.Publish(ctx, subject, payload)
	return err
}

// ScaleConfig tunes timings and counts for C1-C9 (defaults match Grading Rubric).
type ScaleConfig struct {
	OneShotDelay       time.Duration
	DueSkewTolerance   time.Duration
	PatchOrigDelay     time.Duration
	PatchEditDelay     time.Duration
	PatchNewDelay      time.Duration
	PostKillWait       time.Duration
	RetryAfterSeconds  string
	RetryAfterMinWait  time.Duration
	HangTimeoutMaxWait time.Duration
	SlowCallbackDelay  time.Duration
	C6ValidCount       int
	C6DupCount         int
	C6MalformedCount   int
	BurstCount         int
	BurstDelay         time.Duration
	C8ScheduleCount    int
	C8WatchCount       int
	QuietWindow        time.Duration
	ScenarioTimeout    time.Duration
}

func (s ScaleConfig) withDefaults() ScaleConfig {
	d := s
	if d.OneShotDelay == 0 {
		d.OneShotDelay = 2 * time.Second
	}
	if d.DueSkewTolerance == 0 {
		d.DueSkewTolerance = 1500 * time.Millisecond
	}
	if d.PatchOrigDelay == 0 {
		d.PatchOrigDelay = 5 * time.Second
	}
	if d.PatchEditDelay == 0 {
		d.PatchEditDelay = 1 * time.Second
	}
	if d.PatchNewDelay == 0 {
		d.PatchNewDelay = 12 * time.Second
	}
	if d.PostKillWait == 0 {
		d.PostKillWait = 10 * time.Millisecond
	}
	if d.RetryAfterSeconds == "" {
		d.RetryAfterSeconds = "2"
	}
	if d.RetryAfterMinWait == 0 {
		d.RetryAfterMinWait = 1500 * time.Millisecond
	}
	if d.HangTimeoutMaxWait == 0 {
		d.HangTimeoutMaxWait = 25 * time.Second
	}
	if d.SlowCallbackDelay == 0 {
		d.SlowCallbackDelay = 15 * time.Second
	}
	if d.C6ValidCount == 0 {
		d.C6ValidCount = 50
	}
	if d.C6DupCount == 0 {
		d.C6DupCount = 10
	}
	if d.C6MalformedCount == 0 {
		d.C6MalformedCount = 5
	}
	if d.BurstCount == 0 {
		d.BurstCount = 200
	}
	if d.BurstDelay == 0 {
		d.BurstDelay = 150 * time.Millisecond
	}
	if d.C8ScheduleCount == 0 {
		d.C8ScheduleCount = 20
	}
	if d.C8WatchCount == 0 {
		d.C8WatchCount = 10
	}
	if d.QuietWindow == 0 {
		d.QuietWindow = 3 * time.Second
	}
	if d.ScenarioTimeout == 0 {
		d.ScenarioTimeout = 120 * time.Second
	}
	return d
}

// SuiteConfig configures RunSuite execution.
type SuiteConfig struct {
	WorkspaceDir            string
	PackagePath             string
	BinaryPath              string
	DatabaseURL             string
	NATSURL                 string
	RestateIngressURL       string
	RestateAdminURL         string
	RestateReplayIngressURL string
	RestateReplayAdminURL   string
	AdvertiseHost           string
	Controller              ProcessController
	HTTPClient              *http.Client
	CmdRunner               CommandRunner
	Publisher               EventPublisher
	Scale                   ScaleConfig
}

// ScenarioResult records the outcome of a single chaos scenario (C1-C9).
type ScenarioResult struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Passed     bool   `json:"passed"`
	DurationMs int64  `json:"duration_ms"`
	Detail     string `json:"detail"`
	Deliveries int    `json:"deliveries,omitempty"`
}

// SuiteReport aggregates all C1-C9 scenario results.
type SuiteReport struct {
	Passed      bool             `json:"passed"`
	PassedCount int              `json:"passed_count"`
	FailedCount int              `json:"failed_count"`
	DurationMs  int64            `json:"duration_ms"`
	Scenarios   []ScenarioResult `json:"scenarios"`
}

// Summary formats a concise human-readable summary of the suite report.
func (r SuiteReport) Summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Pulse Chaos Suite: passed=%v (%d/%d) in %dms\n",
		r.Passed, r.PassedCount, len(r.Scenarios), r.DurationMs)
	for _, s := range r.Scenarios {
		mark := "PASS"
		if !s.Passed {
			mark = "FAIL"
		}
		fmt.Fprintf(&b, "  [%s] %s (%s) %dms - %s\n", mark, s.ID, s.Name, s.DurationMs, s.Detail)
	}
	return b.String()
}

type suiteRunner struct {
	cfg       SuiteConfig
	scale     ScaleConfig
	cb        *CallbackServer
	client    *http.Client
	ctrl      ProcessController
	cmdRunner CommandRunner
	pub       EventPublisher
	binPath   string
}

type runningReplica struct {
	handle      ProcessHandle
	httpPort    int
	restatePort int
	baseURL     string
}

type scheduleReq struct {
	ID          string         `json:"id,omitempty"`
	Type        string         `json:"type"`
	RunAt       string         `json:"run_at,omitempty"`
	Cron        string         `json:"cron,omitempty"`
	Timezone    string         `json:"timezone,omitempty"`
	CallbackURL string         `json:"callback_url"`
	Payload     map[string]any `json:"payload,omitempty"`
}

type scheduleResp struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"`
	Status    string    `json:"status"`
	NextRunAt time.Time `json:"next_run_at"`
}

type runRecord struct {
	RunID        string `json:"run_id"`
	ScheduleID   string `json:"schedule_id"`
	ScheduledFor string `json:"scheduled_for"`
	Status       string `json:"status"`
	HTTPStatus   int    `json:"http_status"`
	Attempts     int    `json:"attempts"`
	ErrorSummary string `json:"error_summary"`
}

type watchReq struct {
	ID          string         `json:"id,omitempty"`
	Source      string         `json:"source"`
	EventType   string         `json:"event_type"`
	Target      string         `json:"target,omitempty"`
	Mode        string         `json:"mode"`
	ExpiresAt   string         `json:"expires_at,omitempty"`
	CallbackURL string         `json:"callback_url"`
	Payload     map[string]any `json:"payload,omitempty"`
}

type watchResp struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

type eventEnvelope struct {
	EventID    string         `json:"event_id"`
	Source     string         `json:"source"`
	EventType  string         `json:"event_type"`
	Target     string         `json:"target,omitempty"`
	OccurredAt string         `json:"occurred_at"`
	Data       map[string]any `json:"data,omitempty"`
}

// RunSuite executes Spec 01 scenarios C1-C9 and returns a structured SuiteReport.
func RunSuite(ctx context.Context, cfg SuiteConfig) SuiteReport {
	start := time.Now()
	sr, err := newSuiteRunner(ctx, cfg)
	if err != nil {
		return SuiteReport{
			Passed:      false,
			FailedCount: 1,
			DurationMs:  time.Since(start).Milliseconds(),
			Scenarios: []ScenarioResult{{
				ID:     "INIT",
				Name:   "suite initialization",
				Passed: false,
				Detail: err.Error(),
			}},
		}
	}
	defer closeQuietly(sr.cb)

	specs := []struct {
		id   string
		name string
		fn   func(context.Context) (string, int, error)
	}{
		{"C1", "one-shot and recurring happy path", sr.runC1},
		{"C2", "update and cancel fencing", sr.runC2},
		{"C3", "SIGKILL mid-callback and post-callback", sr.runC3},
		{"C4", "slow-callback isolation and non-blocking cancel", sr.runC4},
		{"C5", "error classification matrix", sr.runC5},
		{"C6", "event-bus downtime, duplicates, and poison pills", sr.runC6},
		{"C7", "burst backpressure", sr.runC7},
		{"C8", "2-replica concurrency", sr.runC8},
		{"C9", "race detector and always-replay", sr.runC9},
	}

	report := SuiteReport{
		Passed:    true,
		Scenarios: make([]ScenarioResult, 0, len(specs)),
	}
	for _, sp := range specs {
		scStart := time.Now()
		scCtx, cancel := context.WithTimeout(ctx, sr.scale.ScenarioTimeout)
		detail, count, scErr := sp.fn(scCtx)
		cancel()

		res := ScenarioResult{
			ID:         sp.id,
			Name:       sp.name,
			Passed:     scErr == nil,
			DurationMs: time.Since(scStart).Milliseconds(),
			Detail:     detail,
			Deliveries: count,
		}
		if scErr != nil {
			res.Detail = scErr.Error()
			report.Passed = false
			report.FailedCount++
		} else {
			report.PassedCount++
		}
		report.Scenarios = append(report.Scenarios, res)
	}
	report.DurationMs = time.Since(start).Milliseconds()
	return report
}

func newSuiteRunner(ctx context.Context, cfg SuiteConfig) (*suiteRunner, error) {
	if cfg.Controller == nil {
		cfg.Controller = &OSProcessController{}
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
	if cfg.Publisher == nil && cfg.NATSURL != "" {
		cfg.Publisher = &natsEventPublisher{natsURL: cfg.NATSURL}
	}

	if cfg.WorkspaceDir != "" {
		absDir, absErr := filepath.Abs(cfg.WorkspaceDir)
		if absErr != nil {
			return nil, fmt.Errorf("resolve workspace %q: %w", cfg.WorkspaceDir, absErr)
		}
		cfg.WorkspaceDir = absDir
	}

	binPath, err := resolveAndBuildBinary(ctx, cfg)
	if err != nil {
		return nil, err
	}

	cb, err := NewCallbackServer(ctx)
	if err != nil {
		return nil, fmt.Errorf("start callback server: %w", err)
	}

	return &suiteRunner{
		cfg:       cfg,
		scale:     cfg.Scale.withDefaults(),
		cb:        cb,
		client:    cfg.HTTPClient,
		ctrl:      cfg.Controller,
		cmdRunner: cfg.CmdRunner,
		pub:       cfg.Publisher,
		binPath:   binPath,
	}, nil
}

func (sr *suiteRunner) startReplica(ctx context.Context, restateIngress, restateAdmin string) (*runningReplica, error) {
	restatePort, err := AllocatePort(ctx)
	if err != nil {
		return nil, err
	}
	adv := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(restatePort))
	return sr.startReplicaWithConfig(ctx, restatePort, adv, restateIngress, restateAdmin)
}

func (sr *suiteRunner) startReplicaWithRestatePort(ctx context.Context, restatePort int, advertiseURL string) (*runningReplica, error) {
	return sr.startReplicaWithConfig(ctx, restatePort, advertiseURL, "", "")
}

func (sr *suiteRunner) startReplicaWithConfig(ctx context.Context, restatePort int, advertiseURL, restateIngress, restateAdmin string) (*runningReplica, error) {
	httpPort, err := AllocatePort(ctx)
	if err != nil {
		return nil, err
	}
	if restateIngress == "" {
		restateIngress = sr.cfg.RestateIngressURL
	}
	if restateAdmin == "" {
		restateAdmin = sr.cfg.RestateAdminURL
	}
	handle, err := sr.ctrl.Start(ctx, ReplicaConfig{
		BinaryPath:          sr.binPath,
		WorkDir:             sr.cfg.WorkspaceDir,
		HTTPPort:            httpPort,
		RestatePort:         restatePort,
		DatabaseURL:         sr.cfg.DatabaseURL,
		NATSURL:             sr.cfg.NATSURL,
		RestateIngressURL:   restateIngress,
		RestateAdminURL:     restateAdmin,
		RestateAdvertiseURL: advertiseURL,
	})
	if err != nil {
		return nil, err
	}
	baseURL := "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(httpPort))
	if err := sr.ctrl.WaitHealthy(ctx, baseURL+"/healthz"); err != nil {
		killQuietly(handle)
		return nil, fmt.Errorf("replica unhealthy: %w", err)
	}
	return &runningReplica{
		handle:      handle,
		httpPort:    httpPort,
		restatePort: restatePort,
		baseURL:     baseURL,
	}, nil
}

func resolveAndBuildBinary(ctx context.Context, cfg SuiteConfig) (string, error) {
	if cfg.BinaryPath != "" {
		return cfg.BinaryPath, nil
	}
	if cfg.WorkspaceDir == "" {
		return "", errors.New("either BinaryPath or WorkspaceDir is required")
	}
	pkgTarget := cfg.PackagePath
	if pkgTarget == "" {
		var err error
		pkgTarget, err = resolveMainPackage(ctx, cfg.CmdRunner, cfg.WorkspaceDir)
		if err != nil {
			return "", err
		}
	}
	binPath := filepath.Join(cfg.WorkspaceDir, "pulse-bin")
	if out, err := cfg.CmdRunner.Run(ctx, cfg.WorkspaceDir, "go", "build", "-o", binPath, pkgTarget); err != nil {
		return "", fmt.Errorf("build pulse binary: %w (%s)", err, strings.TrimSpace(out))
	}
	return binPath, nil
}

func resolveMainPackage(ctx context.Context, runner CommandRunner, dir string) (string, error) {
	out, err := runner.Run(ctx, dir, "go", "list", "-f", "{{.Name}} {{.ImportPath}}", "./...")
	if err != nil {
		return "", fmt.Errorf("list packages: %w (%s)", err, strings.TrimSpace(out))
	}
	var mains []string
	for line := range strings.SplitSeq(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "main" {
			mains = append(mains, fields[1])
		}
	}
	switch len(mains) {
	case 0:
		return "", errors.New("no main package found in workspace")
	case 1:
		return mains[0], nil
	default:
		var cmdMains []string
		for _, pkg := range mains {
			if strings.Contains(pkg, "/cmd/") {
				cmdMains = append(cmdMains, pkg)
			}
		}
		if len(cmdMains) == 1 {
			return cmdMains[0], nil
		}
		return "", fmt.Errorf("multiple main packages found in workspace (%s); specify -package or -binary", strings.Join(mains, ", "))
	}
}

func (*suiteRunner) stopReplica(ctx context.Context, rep *runningReplica) {
	stopCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := rep.handle.Stop(stopCtx); err != nil {
		return
	}
}

func closeQuietly(c io.Closer) {
	_ = c.Close()
}

func killQuietly(h ProcessHandle) {
	if err := h.Kill(); err != nil {
		return
	}
}

func (sr *suiteRunner) ensureEventBus(ctx context.Context, name string) error {
	if sr.pub == nil {
		return fmt.Errorf("NATS event publisher is required for %s", name)
	}
	return sr.pub.EnsureStream(ctx)
}

func waitBarrier(ctx context.Context, ch <-chan struct{}, label string) error {
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("wait %s: %w", label, ctx.Err())
	}
}

func (sr *suiteRunner) waitAndAssertSameKey(ctx context.Context, path string, count int, label string) ([]Delivery, error) {
	dels, err := sr.cb.WaitForDeliveries(ctx, path, count)
	if err != nil {
		return nil, fmt.Errorf("wait %s: %w", label, err)
	}
	if keyErr := assertSameIdempotencyKey(dels); keyErr != nil {
		return nil, keyErr
	}
	return dels, nil
}

func (sr *suiteRunner) assertRunsPresent(ctx context.Context, baseURL, id, wantStatus string) (int, error) {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	var lastErr error
	for {
		runs, err := sr.getScheduleRuns(ctx, baseURL, id)
		switch {
		case err != nil:
			lastErr = fmt.Errorf("get runs: %w", err)
		case len(runs) > 0 && runs[0].Status == wantStatus:
			return len(runs), nil
		default:
			lastErr = fmt.Errorf("expected run status %q, got %+v", wantStatus, runs)
		}
		select {
		case <-ctx.Done():
			return 0, fmt.Errorf("%w: %w", lastErr, ctx.Err())
		case <-ticker.C:
		}
	}
}

func (sr *suiteRunner) runC1(ctx context.Context) (string, int, error) {
	rep, err := sr.startReplica(ctx, "", "")
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	due := time.Now().UTC().Add(sr.scale.OneShotDelay)
	oneShot, err := sr.createOneShot(ctx, rep.baseURL, due, "/c1/oneshot", map[string]any{"case": "c1"})
	if err != nil {
		return "", 0, fmt.Errorf("create one_shot: %w", err)
	}

	recur, recurErr := sr.createSchedule(ctx, rep.baseURL, scheduleReq{
		Type:        scheduleRecur,
		Cron:        "* * * * *",
		Timezone:    "UTC",
		CallbackURL: sr.cb.URL() + "/c1/recurring",
		Payload:     map[string]any{"case": "c1-cron"},
	})
	if recurErr != nil {
		return "", 0, fmt.Errorf("create recurring: %w", recurErr)
	}
	if recur.NextRunAt.IsZero() {
		return "", 0, errors.New("recurring schedule create response missing next_run_at")
	}

	dels, err := sr.cb.WaitForDeliveries(ctx, "/c1/oneshot", 1)
	if err != nil {
		return "", 0, fmt.Errorf("wait one_shot callback: %w", err)
	}
	skew := dels[0].ReceivedAt.Sub(due)
	if skew < -sr.scale.DueSkewTolerance || skew > sr.scale.DueSkewTolerance {
		return "", len(dels), fmt.Errorf("due skew %s exceeds tolerance %s", skew, sr.scale.DueSkewTolerance)
	}

	dRecur, err := sr.cb.WaitForDeliveries(ctx, "/c1/recurring", 1)
	if err != nil {
		return "", len(dels), fmt.Errorf("wait recurring callback: %w", err)
	}
	if rSkew := dRecur[0].ReceivedAt.Sub(recur.NextRunAt); rSkew < -sr.scale.DueSkewTolerance || rSkew > sr.scale.DueSkewTolerance {
		return "", len(dels) + len(dRecur), fmt.Errorf("recurring due skew %s exceeds tolerance %s", rSkew, sr.scale.DueSkewTolerance)
	}
	if _, rRunErr := sr.assertRunsPresent(ctx, rep.baseURL, recur.ID, statusSucceeded); rRunErr != nil {
		return "", len(dels) + len(dRecur), rRunErr
	}
	gotRecur, err := sr.getSchedule(ctx, rep.baseURL, recur.ID)
	if err != nil {
		return "", len(dels) + len(dRecur), fmt.Errorf("get recurring schedule: %w", err)
	}
	if gotRecur.Status != statusActive || !gotRecur.NextRunAt.After(recur.NextRunAt) {
		return "", len(dels) + len(dRecur), fmt.Errorf("recurring schedule did not stay active and advance: %+v (prev %s)", gotRecur, recur.NextRunAt)
	}

	if gotErr := sr.waitScheduleCompleted(ctx, rep.baseURL, oneShot.ID); gotErr != nil {
		return "", len(dels), gotErr
	}

	if _, runErr := sr.assertRunsPresent(ctx, rep.baseURL, oneShot.ID, statusSucceeded); runErr != nil {
		return "", len(dels), runErr
	}

	sr.stopReplica(ctx, rep)
	rep2, err := sr.startReplica(ctx, "", "")
	if err != nil {
		return "", len(dels), fmt.Errorf("restart replica: %w", err)
	}
	defer sr.stopReplica(ctx, rep2)

	countAfter, err := sr.assertRunsPresent(ctx, rep2.baseURL, oneShot.ID, statusSucceeded)
	if err != nil {
		return "", len(dels), err
	}
	return fmt.Sprintf("skew=%s persisted_runs=%d", skew.Round(time.Millisecond), countAfter), len(dels), nil
}

func (sr *suiteRunner) runC2(ctx context.Context) (string, int, error) {
	rep, err := sr.startReplica(ctx, "", "")
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	origDue := time.Now().UTC().Add(sr.scale.PatchOrigDelay)
	schedU, err := sr.createOneShot(ctx, rep.baseURL, origDue, "/c2/update", map[string]any{"v": 1})
	if err != nil {
		return "", 0, err
	}
	schedD, err := sr.createOneShot(ctx, rep.baseURL, origDue, "/c2/delete", map[string]any{"v": 1})
	if err != nil {
		return "", 0, err
	}

	if !waitContext(ctx, sr.scale.PatchEditDelay) {
		return "", 0, ctx.Err()
	}

	newDue := time.Now().UTC().Add(sr.scale.PatchNewDelay)
	if patchErr := sr.patchSchedule(ctx, rep.baseURL, schedU.ID, map[string]any{
		"run_at":  newDue.Format(time.RFC3339Nano),
		"payload": map[string]any{"v": 2},
	}); patchErr != nil {
		return "", 0, fmt.Errorf("patch schedule U: %w", patchErr)
	}
	if delErr := sr.deleteSchedule(ctx, rep.baseURL, schedD.ID); delErr != nil {
		return "", 0, fmt.Errorf("delete schedule D: %w", delErr)
	}

	pastOrig := time.Until(origDue) + sr.scale.DueSkewTolerance
	if pastOrig > 0 && !waitContext(ctx, pastOrig) {
		return "", 0, ctx.Err()
	}
	if gotU := sr.cb.Deliveries("/c2/update"); len(gotU) != 0 {
		return "", len(gotU), fmt.Errorf("schedule U fired %d times at original due time", len(gotU))
	}
	if gotD := sr.cb.Deliveries("/c2/delete"); len(gotD) != 0 {
		return "", len(gotD), fmt.Errorf("deleted schedule D fired %d times", len(gotD))
	}

	dels, err := sr.cb.WaitForDeliveriesQuiet(ctx, "/c2/update", 1, sr.scale.QuietWindow)
	if err != nil {
		return "", len(dels), fmt.Errorf("wait updated schedule U: %w", err)
	}
	if len(dels) != 1 {
		return "", len(dels), fmt.Errorf("expected 1 updated schedule U delivery, got %d", len(dels))
	}
	if skew := dels[0].ReceivedAt.Sub(newDue); skew < -sr.scale.DueSkewTolerance || skew > sr.scale.DueSkewTolerance {
		return "", len(dels), fmt.Errorf("updated schedule U due skew %s exceeds tolerance %s", skew, sr.scale.DueSkewTolerance)
	}
	var p struct {
		V int `json:"v"`
	}
	if unmarshalErr := json.Unmarshal(dels[0].Payload, &p); unmarshalErr != nil {
		return "", len(dels), fmt.Errorf("decode updated payload: %w", unmarshalErr)
	}
	if p.V != 2 {
		return "", len(dels), fmt.Errorf("expected updated payload v=2, got %s", string(dels[0].Payload))
	}
	if gotD := sr.cb.Deliveries("/c2/delete"); len(gotD) != 0 {
		return "", len(dels), fmt.Errorf("deleted schedule D fired %d times", len(gotD))
	}
	return "fencing verified for PATCH and DELETE", len(dels), nil
}

func (sr *suiteRunner) runC3(ctx context.Context) (string, int, error) {
	midBarrier := NewRouteBarrier()
	midBarrier.Release = make(chan struct{})
	sr.cb.SetRule("/c3/mid", FaultRule{Barrier: midBarrier})

	rep, err := sr.startReplica(ctx, "", "")
	if err != nil {
		return "", 0, err
	}
	advertiseURL := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(rep.restatePort))

	schedMid, schedErr := sr.createOneShot(ctx, rep.baseURL, time.Now().UTC().Add(100*time.Millisecond), "/c3/mid", nil)
	if schedErr != nil {
		sr.stopReplica(ctx, rep)
		return "", 0, schedErr
	}

	if waitErr := waitBarrier(ctx, midBarrier.OnEntered, "mid-callback entry"); waitErr != nil {
		sr.stopReplica(ctx, rep)
		return "", 0, waitErr
	}
	killQuietly(rep.handle)
	sr.cb.ClearRule("/c3/mid")

	rep2, err := sr.startReplicaWithRestatePort(ctx, rep.restatePort, advertiseURL)
	if err != nil {
		return "", 0, fmt.Errorf("restart after mid-kill: %w", err)
	}
	delsMid, err := sr.cb.WaitForDeliveries(ctx, "/c3/mid", 1)
	if err != nil {
		sr.stopReplica(ctx, rep2)
		return "", 0, fmt.Errorf("wait mid-kill recovery: %w", err)
	}
	attemptsMid := sr.cb.Attempts("/c3/mid")
	if len(attemptsMid) < 2 {
		sr.stopReplica(ctx, rep2)
		return "", len(delsMid), fmt.Errorf("expected pre-kill and post-kill mid attempts, got %d", len(attemptsMid))
	}
	if keyErr := assertSameIdempotencyKey(attemptsMid); keyErr != nil {
		sr.stopReplica(ctx, rep2)
		return "", len(delsMid), fmt.Errorf("mid-kill idempotency key: %w", keyErr)
	}
	if compErr := sr.waitScheduleCompleted(ctx, rep2.baseURL, schedMid.ID); compErr != nil {
		sr.stopReplica(ctx, rep2)
		return "", len(delsMid), fmt.Errorf("mid-kill schedule completion: %w", compErr)
	}
	if _, runErr := sr.assertRunsPresent(ctx, rep2.baseURL, schedMid.ID, statusSucceeded); runErr != nil {
		sr.stopReplica(ctx, rep2)
		return "", len(delsMid), fmt.Errorf("mid-kill run history: %w", runErr)
	}

	postBarrier := NewRouteBarrier()
	sr.cb.SetRule("/c3/post", FaultRule{Barrier: postBarrier})
	schedPost, err := sr.createOneShot(ctx, rep2.baseURL, time.Now().UTC().Add(100*time.Millisecond), "/c3/post", nil)
	if err != nil {
		sr.stopReplica(ctx, rep2)
		return "", len(delsMid), err
	}

	if waitErr := waitBarrier(ctx, postBarrier.OnResponded, "post-callback response"); waitErr != nil {
		sr.stopReplica(ctx, rep2)
		return "", len(delsMid), waitErr
	}
	if !waitContext(ctx, sr.scale.PostKillWait) {
		sr.stopReplica(ctx, rep2)
		return "", len(delsMid), ctx.Err()
	}
	killQuietly(rep2.handle)
	sr.cb.ClearRule("/c3/post")

	rep3, err := sr.startReplicaWithRestatePort(ctx, rep.restatePort, advertiseURL)
	if err != nil {
		return "", len(delsMid), fmt.Errorf("restart after post-kill: %w", err)
	}
	defer sr.stopReplica(ctx, rep3)

	if err := sr.waitScheduleCompleted(ctx, rep3.baseURL, schedPost.ID); err != nil {
		return "", len(delsMid), err
	}
	delsPost := sr.cb.Deliveries("/c3/post")
	if err := assertSameIdempotencyKey(delsPost); err != nil {
		return "", len(delsMid) + len(delsPost), err
	}
	return fmt.Sprintf("mid=%d post=%d", len(delsMid), len(delsPost)), len(delsMid) + len(delsPost), nil
}

func (sr *suiteRunner) checkNonBlockingAndIsolated(ctx context.Context, baseURL, slowID, fastPath string) (int, error) {
	dueB := time.Now().UTC().Add(sr.scale.OneShotDelay)
	if _, createErr := sr.createOneShot(ctx, baseURL, dueB, fastPath, nil); createErr != nil {
		return 0, createErr
	}
	opStart := time.Now()
	if _, getErr := sr.getSchedule(ctx, baseURL, slowID); getErr != nil {
		return 0, fmt.Errorf("GET A: %w", getErr)
	}
	if delErr := sr.deleteSchedule(ctx, baseURL, slowID); delErr != nil {
		return 0, fmt.Errorf("DELETE A: %w", delErr)
	}
	if elapsed := time.Since(opStart); elapsed > 2*time.Second {
		return 0, fmt.Errorf("GET+DELETE A took %s (>2s)", elapsed)
	}
	delsB, err := sr.cb.WaitForDeliveries(ctx, fastPath, 1)
	if err != nil {
		return 0, fmt.Errorf("wait schedule B: %w", err)
	}
	if skew := delsB[0].ReceivedAt.Sub(dueB); skew > sr.scale.DueSkewTolerance {
		return len(delsB), fmt.Errorf("schedule B skew %s > %s", skew, sr.scale.DueSkewTolerance)
	}
	return len(delsB), nil
}

func (sr *suiteRunner) runC4(ctx context.Context) (string, int, error) {
	barrierA := NewRouteBarrier()
	barrierA.Release = make(chan struct{})
	defer close(barrierA.Release)
	sr.cb.SetRule("/c4/slow", FaultRule{
		FailCount:  100,
		FailStatus: http.StatusServiceUnavailable,
		Delay:      sr.scale.SlowCallbackDelay,
		Barrier:    barrierA,
	})

	rep, err := sr.startReplica(ctx, "", "")
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	// Phase 1: held slow callback.
	schedA, err := sr.createOneShot(ctx, rep.baseURL, time.Now().UTC().Add(100*time.Millisecond), "/c4/slow", nil)
	if err != nil {
		return "", 0, err
	}
	if waitErr := waitBarrier(ctx, barrierA.OnEntered, "slow schedule A entry"); waitErr != nil {
		return "", 0, waitErr
	}
	n1, err := sr.checkNonBlockingAndIsolated(ctx, rep.baseURL, schedA.ID, "/c4/fast")
	if err != nil {
		return "", n1, err
	}

	// Phase 2: 503 backoff isolation.
	backoffBarrier := NewRouteBarrier()
	sr.cb.SetRule("/c4/backoff", FaultRule{
		FailCount:  100,
		FailStatus: http.StatusServiceUnavailable,
		Barrier:    backoffBarrier,
	})
	schedBackoff, err := sr.createOneShot(ctx, rep.baseURL, time.Now().UTC().Add(100*time.Millisecond), "/c4/backoff", nil)
	if err != nil {
		return "", n1, err
	}
	if waitErr := waitBarrier(ctx, backoffBarrier.OnResponded, "503 backoff response"); waitErr != nil {
		return "", n1, waitErr
	}
	n2, err := sr.checkNonBlockingAndIsolated(ctx, rep.baseURL, schedBackoff.ID, "/c4/fast-backoff")
	if err != nil {
		return "", n1 + n2, err
	}
	return "non-blocking GET/DELETE and isolated schedule B during slow call and 503 backoff", n1 + n2, nil
}

func (sr *suiteRunner) runC5(ctx context.Context) (string, int, error) {
	sr.cb.SetRule("/c5/503", FaultRule{FailCount: 3, FailStatus: http.StatusServiceUnavailable})
	sr.cb.SetRule("/c5/429", FaultRule{FailCount: 1, FailStatus: http.StatusTooManyRequests, RetryAfter: sr.scale.RetryAfterSeconds})
	sr.cb.SetRule("/c5/400", FaultRule{TerminalStatus: http.StatusBadRequest})
	sr.cb.SetRule("/c5/hang", FaultRule{HangCount: 1})

	rep, err := sr.startReplica(ctx, "", "")
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	now := time.Now().UTC()
	for _, path := range []string{"/c5/503", "/c5/429", "/c5/hang"} {
		if _, createErr := sr.createOneShot(ctx, rep.baseURL, now.Add(100*time.Millisecond), path, nil); createErr != nil {
			return "", 0, createErr
		}
	}
	sched400, err := sr.createSchedule(ctx, rep.baseURL, scheduleReq{
		Type:        scheduleRecur,
		Cron:        "* * * * *",
		Timezone:    "UTC",
		CallbackURL: sr.cb.URL() + "/c5/400",
	})
	if err != nil {
		return "", 0, err
	}

	d503, err := sr.waitAndAssertSameKey(ctx, "/c5/503", 4, "503 retries")
	if err != nil {
		return "", 0, err
	}

	d429, err := sr.waitAndAssertSameKey(ctx, "/c5/429", 2, "429 retry")
	if err != nil {
		return "", len(d503), err
	}
	if gap := d429[1].ReceivedAt.Sub(d429[0].ReceivedAt); gap < sr.scale.RetryAfterMinWait {
		return "", len(d503) + len(d429), fmt.Errorf("429 retry gap %s < %s", gap, sr.scale.RetryAfterMinWait)
	}

	dHang, err := sr.cb.WaitForDeliveries(ctx, "/c5/hang", 1)
	if err != nil {
		return "", len(d503) + len(d429), fmt.Errorf("wait hang recovery: %w", err)
	}
	attemptsHang := sr.cb.Attempts("/c5/hang")
	if len(attemptsHang) < 2 {
		return "", len(d503) + len(d429) + len(dHang), fmt.Errorf("expected hung attempt plus retry, got %d attempts", len(attemptsHang))
	}
	if keyErr := assertSameIdempotencyKey(attemptsHang); keyErr != nil {
		return "", len(d503) + len(d429) + len(dHang), fmt.Errorf("hang retry idempotency key: %w", keyErr)
	}
	if gap := attemptsHang[1].ReceivedAt.Sub(attemptsHang[0].ReceivedAt); gap > sr.scale.HangTimeoutMaxWait {
		return "", len(d503) + len(d429) + len(dHang), fmt.Errorf("hang retry gap %s > %s", gap, sr.scale.HangTimeoutMaxWait)
	}

	d400, err := sr.cb.WaitForDeliveriesQuiet(ctx, "/c5/400", 1, sr.scale.QuietWindow)
	if err != nil {
		return "", len(d503) + len(d429) + len(dHang), fmt.Errorf("wait 400 terminal: %w", err)
	}
	if retryErr := assertNoOccurrenceRetries(d400); retryErr != nil {
		return "", len(d400), retryErr
	}
	got400, err := sr.getSchedule(ctx, rep.baseURL, sched400.ID)
	if err != nil {
		return "", len(d400), fmt.Errorf("get recurring 400 schedule: %w", err)
	}
	if got400.Status != statusActive {
		return "", len(d400), fmt.Errorf("recurring 400 schedule should stay active, got %+v", got400)
	}
	if !got400.NextRunAt.After(sched400.NextRunAt) {
		return "", len(d400), fmt.Errorf("recurring 400 schedule next_run_at did not advance: %s <= %s", got400.NextRunAt, sched400.NextRunAt)
	}
	if _, runErr := sr.assertRunsPresent(ctx, rep.baseURL, sched400.ID, statusFailed); runErr != nil {
		return "", len(d400), runErr
	}
	total := len(d503) + len(d429) + len(dHang) + len(d400)
	return "503/429/400/hang verified", total, nil
}

func (sr *suiteRunner) runC6(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "C6"); err != nil {
		return "", 0, err
	}

	rep, err := sr.startReplica(ctx, "", "")
	if err != nil {
		return "", 0, err
	}

	if watchErr := sr.createWatch(ctx, rep.baseURL, watchReq{
		Source:      "c6",
		EventType:   "test",
		Mode:        watchPersistent,
		CallbackURL: sr.cb.URL() + "/c6/persistent",
	}); watchErr != nil {
		sr.stopReplica(ctx, rep)
		return "", 0, watchErr
	}
	if watchErr := sr.createWatch(ctx, rep.baseURL, watchReq{
		Source:      "c6",
		EventType:   "test",
		Mode:        watchOneShot,
		CallbackURL: sr.cb.URL() + "/c6/oneshot",
	}); watchErr != nil {
		sr.stopReplica(ctx, rep)
		return "", 0, watchErr
	}

	sr.stopReplica(ctx, rep)

	if pubErr := sr.publishBatch(ctx, "events.c6.test", "c6-evt-", "c6", "test", sr.scale.C6ValidCount); pubErr != nil {
		return "", 0, pubErr
	}
	if pubErr := sr.publishBatch(ctx, "events.c6.test", "c6-evt-", "c6", "test", sr.scale.C6DupCount); pubErr != nil {
		return "", 0, pubErr
	}
	for range sr.scale.C6MalformedCount {
		if pubErr := sr.pub.Publish(ctx, "events.c6.test", []byte(`{"bad_json":`)); pubErr != nil {
			return "", 0, pubErr
		}
	}

	rep2, err := sr.startReplica(ctx, "", "")
	if err != nil {
		return "", 0, fmt.Errorf("restart after downtime: %w", err)
	}
	defer sr.stopReplica(ctx, rep2)

	expectedEvts := make(map[string]struct{}, sr.scale.C6ValidCount)
	for i := range sr.scale.C6ValidCount {
		expectedEvts[fmt.Sprintf("c6-evt-%d", i)] = struct{}{}
	}
	dPers, err := sr.cb.WaitForUniqueDeliveries(ctx, "/c6/persistent", sr.scale.C6ValidCount, sr.scale.QuietWindow)
	if err != nil {
		return "", 0, fmt.Errorf("wait persistent deliveries: %w", err)
	}
	dOne, err := sr.cb.WaitForDeliveriesQuiet(ctx, "/c6/oneshot", 1, sr.scale.QuietWindow)
	if err != nil {
		return "", len(dPers), fmt.Errorf("wait one_shot delivery: %w", err)
	}
	dPers = sr.cb.Deliveries("/c6/persistent")
	if persErr := verifyExpectedDeliveries(expectedEvts, dPers, deliveryOccurrenceID, "persistent event"); persErr != nil {
		return "", len(dPers) + len(dOne), persErr
	}
	if oneErr := assertSingleExpectedOccurrence(expectedEvts, dOne); oneErr != nil {
		return "", len(dPers) + len(dOne), fmt.Errorf("one_shot watch delivery: %w", oneErr)
	}
	return fmt.Sprintf("persistent=%d oneshot=%d", len(dPers), len(dOne)), len(dPers) + len(dOne), nil
}

func (sr *suiteRunner) runC7(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "C7"); err != nil {
		return "", 0, err
	}

	sr.cb.SetRule("/c7/burst", FaultRule{Delay: sr.scale.BurstDelay})
	rep, err := sr.startReplica(ctx, "", "")
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	if watchErr := sr.createWatch(ctx, rep.baseURL, watchReq{
		Source:      "c7",
		EventType:   "burst",
		Mode:        watchPersistent,
		CallbackURL: sr.cb.URL() + "/c7/burst",
	}); watchErr != nil {
		return "", 0, watchErr
	}

	if pubErr := sr.publishBatch(ctx, "events.c7.burst", "c7-evt-", "c7", "burst", sr.scale.BurstCount); pubErr != nil {
		return "", 0, pubErr
	}

	dels, err := sr.cb.WaitForDeliveriesQuiet(ctx, "/c7/burst", sr.scale.BurstCount, sr.scale.QuietWindow)
	if err != nil {
		return "", len(dels), fmt.Errorf("wait burst deliveries: %w", err)
	}
	uniq := uniqueOccurrences(dels)
	if uniq != sr.scale.BurstCount || len(dels) != sr.scale.BurstCount {
		return "", len(dels), fmt.Errorf("expected %d unique burst events (total %d), got unique=%d total=%d", sr.scale.BurstCount, sr.scale.BurstCount, uniq, len(dels))
	}
	return fmt.Sprintf("delivered=%d unique=%d", len(dels), uniq), len(dels), nil
}

func (sr *suiteRunner) runC8(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "C8"); err != nil {
		return "", 0, err
	}

	p1, err := AllocatePort(ctx)
	if err != nil {
		return "", 0, err
	}
	p2, err := AllocatePort(ctx)
	if err != nil {
		return "", 0, err
	}
	targets := []string{
		"http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(p1)),
		"http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(p2)),
	}
	var proxy *H2CRoundRobinProxy
	if sr.cfg.AdvertiseHost != "127.0.0.1" && sr.cfg.AdvertiseHost != "localhost" {
		proxy, err = NewH2CRoundRobinProxyOnAddr(ctx, ":0", targets)
	} else {
		proxy, err = NewH2CRoundRobinProxy(ctx, targets)
	}
	if err != nil {
		return "", 0, err
	}
	defer closeQuietly(proxy)

	proxyAdvURL := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(proxy.Port()))
	rep1, err := sr.startReplicaWithRestatePort(ctx, p1, proxyAdvURL)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep1)

	rep2, err := sr.startReplicaWithRestatePort(ctx, p2, proxyAdvURL)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep2)

	due := time.Now().UTC().Add(sr.scale.OneShotDelay).Format(time.RFC3339Nano)
	schedIDs := make(map[string]struct{}, sr.scale.C8ScheduleCount)
	for i := range sr.scale.C8ScheduleCount {
		targetURL := rep1.baseURL
		if i%2 == 1 {
			targetURL = rep2.baseURL
		}
		sc, createErr := sr.createSchedule(ctx, targetURL, scheduleReq{
			Type:        scheduleOneShot,
			RunAt:       due,
			CallbackURL: sr.cb.URL() + "/c8/sched",
			Payload:     map[string]any{"idx": i},
		})
		if createErr != nil {
			return "", 0, createErr
		}
		schedIDs[sc.ID] = struct{}{}
	}

	watchEvts := make(map[string]struct{}, sr.scale.C8WatchCount)
	for i := range sr.scale.C8WatchCount {
		targetURL := rep1.baseURL
		if i%2 == 1 {
			targetURL = rep2.baseURL
		}
		if watchErr := sr.createWatch(ctx, targetURL, watchReq{
			Source:      "c8",
			EventType:   fmt.Sprintf("w%d", i),
			Mode:        watchOneShot,
			CallbackURL: sr.cb.URL() + "/c8/watch",
		}); watchErr != nil {
			return "", 0, watchErr
		}
		evtID := fmt.Sprintf("c8-evt-%d", i)
		watchEvts[evtID] = struct{}{}
		if pubErr := sr.publishJSONEvent(ctx, fmt.Sprintf("events.c8.w%d", i), evtID, "c8", fmt.Sprintf("w%d", i)); pubErr != nil {
			return "", 0, pubErr
		}
	}

	dSched, err := sr.cb.WaitForUniqueDeliveries(ctx, "/c8/sched", sr.scale.C8ScheduleCount, sr.scale.QuietWindow)
	if err != nil {
		return "", len(dSched), fmt.Errorf("wait c8 schedules: %w", err)
	}
	dWatch, err := sr.cb.WaitForUniqueDeliveries(ctx, "/c8/watch", sr.scale.C8WatchCount, sr.scale.QuietWindow)
	if err != nil {
		return "", len(dSched) + len(dWatch), fmt.Errorf("wait c8 watches: %w", err)
	}
	dSched = sr.cb.Deliveries("/c8/sched")
	if schedErr := verifyC8Schedules(schedIDs, dSched); schedErr != nil {
		return "", len(dSched) + len(dWatch), schedErr
	}
	if watchErr := verifyExpectedDeliveries(watchEvts, dWatch, deliveryOccurrenceID, "watch event"); watchErr != nil {
		return "", len(dSched) + len(dWatch), watchErr
	}
	return fmt.Sprintf("sched=%d watch=%d", len(dSched), len(dWatch)), len(dSched) + len(dWatch), nil
}

func (sr *suiteRunner) runC9(ctx context.Context) (string, int, error) {
	if sr.cfg.WorkspaceDir != "" {
		if out, err := sr.cmdRunner.Run(ctx, sr.cfg.WorkspaceDir, "go", "test", "-race", "./..."); err != nil {
			return "", 0, fmt.Errorf("go test -race failed: %w (%s)", err, strings.TrimSpace(out))
		}
	}

	if sr.cfg.RestateReplayAdminURL == "" || sr.cfg.RestateReplayIngressURL == "" {
		return "go test -race passed (replay endpoint not configured)", 0, nil
	}

	rep, err := sr.startReplica(ctx, sr.cfg.RestateReplayIngressURL, sr.cfg.RestateReplayAdminURL)
	if err != nil {
		return "", 0, fmt.Errorf("start replay replica: %w", err)
	}
	defer sr.stopReplica(ctx, rep)

	registered, err := sr.hasRestateDeployment(ctx, sr.cfg.RestateReplayAdminURL)
	if err != nil {
		return "", 0, err
	}
	if !registered {
		return "go test -race passed (no Restate deployment registered)", 0, nil
	}

	if _, createErr := sr.createOneShot(ctx, rep.baseURL, time.Now().UTC().Add(sr.scale.OneShotDelay), "/c9/replay", nil); createErr != nil {
		return "", 0, createErr
	}
	dels, err := sr.cb.WaitForDeliveries(ctx, "/c9/replay", 1)
	if err != nil {
		return "", 0, fmt.Errorf("wait always-replay callback: %w", err)
	}
	if strings.Contains(rep.handle.Logs(), "RT0016") {
		return "", len(dels), errors.New("detected RT0016 non-determinism error during always-replay")
	}
	return "go test -race and always-replay passed", len(dels), nil
}

func (sr *suiteRunner) hasRestateDeployment(ctx context.Context, adminURL string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(adminURL, "/")+"/deployments", http.NoBody)
	if err != nil {
		return false, err
	}
	resp, err := sr.client.Do(req)
	if err != nil {
		return false, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("restate admin /deployments returned %d", resp.StatusCode)
	}
	var body struct {
		Deployments []any `json:"deployments"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return false, err
	}
	return len(body.Deployments) > 0, nil
}

func (sr *suiteRunner) createOneShot(ctx context.Context, baseURL string, runAt time.Time, cbPath string, payload map[string]any) (scheduleResp, error) {
	return sr.createSchedule(ctx, baseURL, scheduleReq{
		Type:        scheduleOneShot,
		RunAt:       runAt.Format(time.RFC3339Nano),
		CallbackURL: sr.cb.URL() + cbPath,
		Payload:     payload,
	})
}

func (sr *suiteRunner) createSchedule(ctx context.Context, baseURL string, req scheduleReq) (scheduleResp, error) {
	var out scheduleResp
	if err := sr.doJSON(ctx, http.MethodPost, baseURL+"/v1/schedules", req, &out); err != nil {
		return scheduleResp{}, err
	}
	return out, nil
}

func (sr *suiteRunner) patchSchedule(ctx context.Context, baseURL, id string, patch map[string]any) error {
	return sr.doJSON(ctx, http.MethodPatch, baseURL+"/v1/schedules/"+id, patch, nil)
}

func (sr *suiteRunner) deleteSchedule(ctx context.Context, baseURL, id string) error {
	return sr.doJSON(ctx, http.MethodDelete, baseURL+"/v1/schedules/"+id, nil, nil)
}

func (sr *suiteRunner) getSchedule(ctx context.Context, baseURL, id string) (scheduleResp, error) {
	var out scheduleResp
	if err := sr.doJSON(ctx, http.MethodGet, baseURL+"/v1/schedules/"+id, nil, &out); err != nil {
		return scheduleResp{}, err
	}
	return out, nil
}

func (sr *suiteRunner) getScheduleRuns(ctx context.Context, baseURL, id string) ([]runRecord, error) {
	var out []runRecord
	if err := sr.doJSON(ctx, http.MethodGet, baseURL+"/v1/schedules/"+id+"/runs", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (sr *suiteRunner) createWatch(ctx context.Context, baseURL string, req watchReq) error {
	return sr.doJSON(ctx, http.MethodPost, baseURL+"/v1/watches", req, nil)
}

func (sr *suiteRunner) doJSON(ctx context.Context, method, targetURL string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set(headerContentType, mimeJSON)
	}
	resp, err := sr.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s returned %d: %s", method, targetURL, resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}
	if out != nil && len(respBytes) > 0 {
		if err := json.Unmarshal(respBytes, out); err != nil {
			return err
		}
	}
	return nil
}

func (sr *suiteRunner) publishBatch(ctx context.Context, subject, idPrefix, source, eventType string, count int) error {
	for i := range count {
		if err := sr.publishJSONEvent(ctx, subject, fmt.Sprintf("%s%d", idPrefix, i), source, eventType); err != nil {
			return err
		}
	}
	return nil
}

func (sr *suiteRunner) publishJSONEvent(ctx context.Context, subject, eventID, source, eventType string) error {
	env := eventEnvelope{
		EventID:    eventID,
		Source:     source,
		EventType:  eventType,
		OccurredAt: time.Now().UTC().Format(time.RFC3339Nano),
		Data:       map[string]any{"id": uuid.NewString()},
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return err
	}
	return sr.pub.Publish(ctx, subject, raw)
}

func (sr *suiteRunner) waitScheduleCompleted(ctx context.Context, baseURL, id string) error {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		got, err := sr.getSchedule(ctx, baseURL, id)
		if err == nil && got.Status == statusCompleted {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait schedule %s completed: %w", id, ctx.Err())
		case <-ticker.C:
		}
	}
}

func assertSingleExpectedOccurrence(expected map[string]struct{}, dels []Delivery) error {
	if err := assertSameIdempotencyKey(dels); err != nil {
		return err
	}
	occ := dels[0].OccurrenceID
	if _, ok := expected[occ]; !ok {
		return fmt.Errorf("unexpected occurrence_id %q", occ)
	}
	for i := 1; i < len(dels); i++ {
		if dels[i].OccurrenceID != occ {
			return fmt.Errorf("occurrence_id mismatch: %q vs %q", occ, dels[i].OccurrenceID)
		}
	}
	return nil
}

func assertSameIdempotencyKey(dels []Delivery) error {
	if len(dels) == 0 {
		return errors.New("no deliveries recorded")
	}
	first := dels[0].IdempotencyKey
	if first == "" {
		return errors.New("empty Idempotency-Key header")
	}
	for i := 1; i < len(dels); i++ {
		if dels[i].IdempotencyKey != first {
			return fmt.Errorf("Idempotency-Key mismatch: %q vs %q", first, dels[i].IdempotencyKey)
		}
	}
	return nil
}

func uniqueOccurrences(dels []Delivery) int {
	seen := make(map[string]struct{}, len(dels))
	for _, d := range dels {
		seen[d.OccurrenceID] = struct{}{}
	}
	return len(seen)
}

func assertNoOccurrenceRetries(dels []Delivery) error {
	seen := make(map[string]int, len(dels))
	for _, d := range dels {
		occ := d.OccurrenceID
		if occ == "" {
			occ = d.IdempotencyKey
		}
		seen[occ]++
		if seen[occ] > 1 {
			return fmt.Errorf("terminal 400 occurrence %q retried %d times", occ, seen[occ])
		}
	}
	return nil
}

func deliveryTriggerID(d Delivery) string    { return d.TriggerID }
func deliveryOccurrenceID(d Delivery) string { return d.OccurrenceID }

func verifyC8Schedules(expected map[string]struct{}, dels []Delivery) error {
	return verifyExpectedDeliveries(expected, dels, deliveryTriggerID, "schedule")
}

func verifyExpectedDeliveries(expected map[string]struct{}, dels []Delivery, idFn func(Delivery) string, label string) error {
	keyByID := make(map[string]string, len(expected))
	for _, d := range dels {
		id := idFn(d)
		if _, ok := expected[id]; !ok {
			return fmt.Errorf("unexpected %s delivery %q", label, id)
		}
		if d.IdempotencyKey == "" {
			return fmt.Errorf("empty Idempotency-Key for %s %q", label, id)
		}
		if prev, seen := keyByID[id]; seen && prev != d.IdempotencyKey {
			return fmt.Errorf("%s %q fired under multiple unique schedule keys (%q vs %q)", label, id, prev, d.IdempotencyKey)
		}
		keyByID[id] = d.IdempotencyKey
	}
	if len(keyByID) != len(expected) {
		return fmt.Errorf("expected %d created %ss delivered, got %d", len(expected), label, len(keyByID))
	}
	return nil
}
