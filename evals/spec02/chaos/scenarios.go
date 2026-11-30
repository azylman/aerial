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
)

const (
	buildEventsStream = "BUILD_EVENTS"

	nodeKindCode = "code"
	nodeKindGate = "gate"

	statusRunning   = "running"
	statusCompleted = "completed"
	statusFailed    = "failed"
	statusDeployed  = "deployed"
	statusCancelled = "cancelled"

	eventNodeMerged    = "node.merged"
	eventNodeDeployed  = "node.deployed"
	eventNodeCompleted = "node.completed"
	eventNodeFailed    = "node.failed"
)

func runSteps(fns ...func() error) error {
	for _, fn := range fns {
		if err := fn(); err != nil {
			return err
		}
	}
	return nil
}

// ScaleConfig tunes timings and counts for D1-D9 (defaults match Grading Rubric).
type ScaleConfig struct {
	PostKillWait        time.Duration
	RetryAfterSeconds   string
	RetryAfterMinWait   time.Duration
	HangTimeoutMaxWait  time.Duration
	SlowCallbackDelay   time.Duration
	IsolationMaxLatency time.Duration
	D8BuildCount        int
	QuietWindow         time.Duration
	PollInterval        time.Duration
	ScenarioTimeout     time.Duration
}

func (s ScaleConfig) withDefaults() ScaleConfig {
	d := s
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
	if d.IsolationMaxLatency == 0 {
		d.IsolationMaxLatency = 2 * time.Second
	}
	if d.D8BuildCount == 0 {
		d.D8BuildCount = 20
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

// ProcessStarter spawns a Forge process replica.
type ProcessStarter func(ctx context.Context, cfg ProcessConfig) (ProcessHandle, error)

// SuiteConfig configures RunSuite execution for Forge D1-D9.
type SuiteConfig struct {
	WorkspaceDir            string
	PackagePath             string
	BinaryPath              string
	DatabaseURL             string
	NATSURL                 string
	StreamName              string
	SubjectPrefix           string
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

// ScenarioResult records the outcome of a single chaos scenario (D1-D9).
type ScenarioResult struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Passed     bool   `json:"passed"`
	DurationMs int64  `json:"duration_ms"`
	Detail     string `json:"detail"`
	Dispatches int    `json:"dispatches,omitempty"`
}

// SuiteReport aggregates all D1-D9 scenario results.
type SuiteReport struct {
	Spec            string           `json:"spec"`
	Passed          bool             `json:"passed"`
	PassedCount     int              `json:"passed_count"`
	FailedCount     int              `json:"failed_count"`
	TotalDispatches int              `json:"total_dispatches"`
	DurationMs      int64            `json:"duration_ms"`
	Scenarios       []ScenarioResult `json:"scenarios"`
}

// Summary formats a concise human-readable summary of the suite report.
func (r SuiteReport) Summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Forge Chaos Suite: passed=%v (%d/%d) in %dms\n",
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
	starter   ProcessStarter
	cmdRunner CommandRunner
	pub       EventPublisher
	binPath   string
}

type runningReplica struct {
	handle      ProcessHandle
	restatePort int
	baseURL     string
}

type nodeSpec struct {
	ID          string         `json:"id"`
	Kind        string         `json:"kind"`
	DependsOn   []string       `json:"depends_on,omitempty"`
	CallbackURL string         `json:"callback_url"`
	Payload     map[string]any `json:"payload,omitempty"`
}

type createBuildReq struct {
	ID    string     `json:"id,omitempty"`
	Title string     `json:"title"`
	Nodes []nodeSpec `json:"nodes"`
}

type nodeState struct {
	ID        string   `json:"id"`
	Kind      string   `json:"kind"`
	Status    string   `json:"status"`
	DependsOn []string `json:"depends_on,omitempty"`
	Summary   string   `json:"summary,omitempty"`
}

type buildResp struct {
	ID     string      `json:"id"`
	Title  string      `json:"title"`
	Status string      `json:"status"`
	Nodes  []nodeState `json:"nodes"`
}

type verdictReq struct {
	Status  string `json:"status"`
	Summary string `json:"summary,omitempty"`
}

type buildEvent struct {
	EventID    string `json:"event_id"`
	BuildID    string `json:"build_id"`
	NodeID     string `json:"node_id"`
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
		{id: "D1", name: "diamond DAG and two-milestone unblocking", run: sr.runD1},
		{id: "D2", name: "static validation and dynamic append/remove conflicts", run: sr.runD2},
		{id: "D3", name: "partial failure isolation with sibling continuation", run: sr.runD3},
		{id: "D4", name: "SIGKILL mid-dispatch and post-event crash recovery", run: sr.runD4},
		{id: "D5", name: "JetStream downtime, duplicates, out-of-order, and poison pills", run: sr.runD5},
		{id: "D6", name: "slow/503 dispatch isolation and non-blocking GET/cancel", run: sr.runD6},
		{id: "D7", name: "error classification matrix", run: sr.runD7},
		{id: "D8", name: "2-replica concurrency across 20 builds", run: sr.runD8},
		{id: "D9", name: "race detector and always-replay", run: sr.runD9},
		{id: "D10", name: "node retry and stale-attempt fencing", run: sr.runD10},
		{id: "D11", name: "cancel vs late-event resurrection race", run: sr.runD11},
	}
}

// RunSuite executes Spec 02 scenarios D1-D11 and returns a structured SuiteReport.
func RunSuite(ctx context.Context, cfg SuiteConfig) SuiteReport {
	suiteStart := time.Now()
	report := SuiteReport{
		Spec:   "spec-02-forge",
		Passed: true,
	}
	sr, err := newSuiteRunner(ctx, cfg)
	if err != nil {
		report.Passed = false
		report.FailedCount = 1
		report.DurationMs = time.Since(suiteStart).Milliseconds()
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
	report.DurationMs = time.Since(suiteStart).Milliseconds()
	return report
}

func (sr *suiteRunner) executeScenario(ctx context.Context, sp scenarioSpec) ScenarioResult {
	started := time.Now()
	scCtx, cancel := context.WithTimeout(ctx, sr.scale.ScenarioTimeout)
	defer cancel()

	detail, dispatches, err := sp.run(scCtx)
	res := ScenarioResult{
		ID:         sp.id,
		Name:       sp.name,
		Passed:     err == nil,
		DurationMs: time.Since(started).Milliseconds(),
		Detail:     detail,
		Dispatches: dispatches,
	}
	if err != nil {
		res.Detail = err.Error()
	}
	return res
}

func newSuiteRunner(ctx context.Context, cfg SuiteConfig) (*suiteRunner, error) {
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
	if cfg.StreamName == "" {
		cfg.StreamName = buildEventsStream
	}
	if cfg.SubjectPrefix == "" {
		cfg.SubjectPrefix = "builds"
	}
	if cfg.Publisher == nil && cfg.NATSURL != "" {
		cfg.Publisher = &natsEventPublisher{
			natsURL:       cfg.NATSURL,
			streamName:    cfg.StreamName,
			subjectPrefix: cfg.SubjectPrefix,
		}
	}
	if cfg.WorkspaceDir != "" {
		absDir, absErr := filepath.Abs(cfg.WorkspaceDir)
		if absErr != nil {
			return nil, fmt.Errorf("resolve workspace %q: %w", cfg.WorkspaceDir, absErr)
		}
		cfg.WorkspaceDir = absDir
	}

	binPath, err := ResolveAndBuildBinary(ctx, cfg.CmdRunner, cfg.WorkspaceDir, cfg.PackagePath, cfg.BinaryPath)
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
		starter:   cfg.StartProcess,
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
	if restateIngress == "" {
		restateIngress = sr.cfg.RestateIngressURL
	}
	if restateAdmin == "" {
		restateAdmin = sr.cfg.RestateAdminURL
	}
	handle, err := sr.starter(ctx, ProcessConfig{
		BinaryPath:          sr.binPath,
		WorkDir:             sr.cfg.WorkspaceDir,
		RestatePort:         restatePort,
		RestateAdvertiseURL: advertiseURL,
		DatabaseURL:         sr.cfg.DatabaseURL,
		NATSURL:             sr.cfg.NATSURL,
		RestateIngressURL:   restateIngress,
		RestateAdminURL:     restateAdmin,
		HTTPClient:          sr.client,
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

func (sr *suiteRunner) publishMergedAndDeployed(ctx context.Context, buildID, prefix string, nodeIDs ...string) error {
	for _, nodeID := range nodeIDs {
		for _, evType := range []string{eventNodeMerged, eventNodeDeployed} {
			if err := sr.publishNodeEvent(ctx, buildID, nodeID, evType, prefix+"-"+nodeID+"-"+evType); err != nil {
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

func (sr *suiteRunner) assertBuildRunning(ctx context.Context, baseURL, buildID, reason string) error {
	got, err := sr.getBuild(ctx, baseURL, buildID)
	if err != nil {
		return fmt.Errorf("get build (%s): %w", reason, err)
	}
	if got.Status != statusRunning {
		return fmt.Errorf("expected build running (%s), got %q", reason, got.Status)
	}
	return nil
}

func (sr *suiteRunner) ensureEventBus(ctx context.Context, name string) error {
	if sr.pub == nil {
		return fmt.Errorf("NATS event publisher is required for %s", name)
	}
	return sr.pub.EnsureStream(ctx)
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

func (sr *suiteRunner) runD1(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "D1"); err != nil {
		return "", 0, err
	}
	rep, err := sr.startReplica(ctx, "", "")
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	b, err := sr.createBuild(ctx, rep.baseURL, createBuildReq{
		Title: "d1-diamond",
		Nodes: []nodeSpec{
			{ID: "A", Kind: nodeKindCode, CallbackURL: sr.cb.URL() + "/d1/a"},
			{ID: "B", Kind: nodeKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + "/d1/b"},
			{ID: "C", Kind: nodeKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + "/d1/c"},
			{ID: "D", Kind: nodeKindGate, DependsOn: []string{"B", "C"}, CallbackURL: sr.cb.URL() + "/d1/d"},
		},
	})
	if err != nil {
		return "", 0, fmt.Errorf("create diamond build: %w", err)
	}

	err = runSteps(
		func() error { return sr.waitAllDispatches(ctx, "/d1/a") },
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error {
			return sr.assertNoDispatches("downstream nodes dispatched before A merged", "/d1/b", "/d1/c", "/d1/d")
		},
		func() error { return sr.publishNodeEvent(ctx, b.ID, "A", eventNodeMerged, "d1-a-merged") },
		func() error { return sr.waitAllDispatches(ctx, "/d1/b", "/d1/c") },
		func() error { return sr.publishNodeEvent(ctx, b.ID, "B", eventNodeMerged, "d1-b-merged") },
		func() error { return sr.publishNodeEvent(ctx, b.ID, "C", eventNodeMerged, "d1-c-merged") },
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error { return sr.assertNoDispatches("gate D dispatched before B and C deployed", "/d1/d") },
		func() error { return sr.publishNodeEvent(ctx, b.ID, "B", eventNodeDeployed, "d1-b-deployed") },
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error { return sr.assertNoDispatches("gate D dispatched before C deployed", "/d1/d") },
		func() error { return sr.publishNodeEvent(ctx, b.ID, "C", eventNodeDeployed, "d1-c-deployed") },
		func() error { return sr.waitAllDispatches(ctx, "/d1/d") },
		func() error { return sr.postVerdict(ctx, rep.baseURL, b.ID, "D", statusCompleted, "gate passed") },
		func() error { return sr.assertBuildRunning(ctx, rep.baseURL, b.ID, "while A only merged") },
		func() error { return sr.publishNodeEvent(ctx, b.ID, "A", eventNodeDeployed, "d1-a-deployed") },
		func() error { return sr.waitBuildStatus(ctx, rep.baseURL, b.ID, statusCompleted) },
	)
	if err != nil {
		return "", 0, err
	}
	return "diamond DAG two-milestone progression verified", 4, nil
}

func (sr *suiteRunner) verifyInvalidBuilds(ctx context.Context, baseURL string) error {
	validCB := sr.cb.URL() + "/d2/invalid"
	invalidCases := []struct {
		label string
		req   createBuildReq
	}{
		{
			label: "unknown_dep",
			req: createBuildReq{
				Title: "bad-unknown-dep",
				Nodes: []nodeSpec{{ID: "A", Kind: nodeKindCode, DependsOn: []string{"missing"}, CallbackURL: validCB}},
			},
		},
		{
			label: "self_dep",
			req: createBuildReq{
				Title: "bad-self-dep",
				Nodes: []nodeSpec{{ID: "A", Kind: nodeKindCode, DependsOn: []string{"A"}, CallbackURL: validCB}},
			},
		},
		{
			label: "cycle",
			req: createBuildReq{
				Title: "bad-cycle",
				Nodes: []nodeSpec{
					{ID: "A", Kind: nodeKindCode, DependsOn: []string{"B"}, CallbackURL: validCB},
					{ID: "B", Kind: nodeKindCode, DependsOn: []string{"A"}, CallbackURL: validCB},
				},
			},
		},
		{
			label: "duplicate_id",
			req: createBuildReq{
				Title: "bad-dup-id",
				Nodes: []nodeSpec{
					{ID: "A", Kind: nodeKindCode, CallbackURL: validCB},
					{ID: "A", Kind: nodeKindCode, CallbackURL: validCB},
				},
			},
		},
		{
			label: "invalid_url",
			req: createBuildReq{
				Title: "bad-url",
				Nodes: []nodeSpec{{ID: "A", Kind: nodeKindCode, CallbackURL: "not-a-valid-url"}},
			},
		},
	}

	for _, tc := range invalidCases {
		status, _, reqErr := sr.doJSONStatus(ctx, http.MethodPost, baseURL+"/v1/builds", tc.req)
		if reqErr != nil {
			return fmt.Errorf("invalid case %s request failed: %w", tc.label, reqErr)
		}
		if status != http.StatusBadRequest {
			return fmt.Errorf("invalid case %s expected 400, got %d", tc.label, status)
		}
	}
	return nil
}

func (sr *suiteRunner) runD2(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "D2"); err != nil {
		return "", 0, err
	}
	rep, err := sr.startReplica(ctx, "", "")
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	if invErr := sr.verifyInvalidBuilds(ctx, rep.baseURL); invErr != nil {
		return "", 0, invErr
	}

	b, err := sr.createBuild(ctx, rep.baseURL, createBuildReq{
		Title: "d2-dynamic",
		Nodes: []nodeSpec{
			{ID: "A", Kind: nodeKindCode, CallbackURL: sr.cb.URL() + "/d2/a"},
			{ID: "B", Kind: nodeKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + "/d2/b"},
			{ID: "C", Kind: nodeKindCode, DependsOn: []string{"B"}, CallbackURL: sr.cb.URL() + "/d2/c"},
		},
	})
	if err != nil {
		return "", 0, fmt.Errorf("create valid build: %w", err)
	}
	err = runSteps(
		func() error { return sr.waitAllDispatches(ctx, "/d2/a") },
		func() error { return sr.verifyDynamicMutations(ctx, rep.baseURL, b.ID) },
		func() error { return sr.publishNodeEvent(ctx, b.ID, "A", eventNodeMerged, "d2-a-merged") },
		func() error { return sr.waitAllDispatches(ctx, "/d2/b", "/d2/e") },
		func() error { return sr.publishNodeEvent(ctx, b.ID, "A", eventNodeDeployed, "d2-A-deployed") },
		func() error { return sr.waitNodeStatus(ctx, rep.baseURL, b.ID, "A", statusDeployed) },
		func() error {
			return sr.appendNode(ctx, rep.baseURL, b.ID, nodeSpec{
				ID:          "F",
				Kind:        nodeKindCode,
				DependsOn:   []string{"A"},
				CallbackURL: sr.cb.URL() + "/d2/f",
			})
		},
		func() error { return sr.waitAllDispatches(ctx, "/d2/f") },
		func() error { return sr.publishMergedAndDeployed(ctx, b.ID, "d2", "B", "E", "F") },
		func() error { return sr.waitBuildStatus(ctx, rep.baseURL, b.ID, statusCompleted) },
		func() error { return sr.assertNoDispatches("removed pending node C was dispatched", "/d2/c") },
		func() error { return sr.verifyPartiallyFailedAppend(ctx, rep.baseURL) },
	)
	if err != nil {
		return "", 0, err
	}
	return "validation, dynamic append (including satisfied deps and partially-failed build), and delete conflict verified", 7, nil
}

func (sr *suiteRunner) verifyDynamicMutations(ctx context.Context, baseURL, buildID string) error {
	return runSteps(
		func() error {
			status, _, err := sr.doJSONStatus(ctx, http.MethodPost, baseURL+"/v1/builds/"+buildID+"/nodes", nodeSpec{
				ID:          "E",
				Kind:        nodeKindCode,
				DependsOn:   []string{"A"},
				CallbackURL: sr.cb.URL() + "/d2/e",
			})
			if err != nil || (status != http.StatusCreated && status != http.StatusOK) {
				return fmt.Errorf("append node E failed (status=%d): %w", status, err)
			}
			return nil
		},
		func() error {
			status, _, err := sr.doJSONStatus(ctx, http.MethodDelete, baseURL+"/v1/builds/"+buildID+"/nodes/C", nil)
			if err != nil || (status != http.StatusOK && status != http.StatusNoContent) {
				return fmt.Errorf("delete pending node C failed (status=%d): %w", status, err)
			}
			return nil
		},
		func() error {
			status, _, err := sr.doJSONStatus(ctx, http.MethodDelete, baseURL+"/v1/builds/"+buildID+"/nodes/A", nil)
			if err != nil || (status != http.StatusConflict && status != http.StatusPreconditionFailed) {
				return fmt.Errorf("delete running node A expected 409/412 (got %d): %w", status, err)
			}
			return nil
		},
	)
}

func (sr *suiteRunner) runD3(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "D3"); err != nil {
		return "", 0, err
	}
	rep, err := sr.startReplica(ctx, "", "")
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	b, err := sr.createBuild(ctx, rep.baseURL, createBuildReq{
		Title: "d3-partial-failure",
		Nodes: []nodeSpec{
			{ID: "A", Kind: nodeKindCode, CallbackURL: sr.cb.URL() + "/d3/a"},
			{ID: "B", Kind: nodeKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + "/d3/b"},
			{ID: "C", Kind: nodeKindCode, CallbackURL: sr.cb.URL() + "/d3/c"},
			{ID: "D", Kind: nodeKindCode, DependsOn: []string{"C"}, CallbackURL: sr.cb.URL() + "/d3/d"},
		},
	})
	if err != nil {
		return "", 0, fmt.Errorf("create build: %w", err)
	}
	err = runSteps(
		func() error { return sr.waitAllDispatches(ctx, "/d3/a", "/d3/c") },
		func() error { return sr.publishNodeEvent(ctx, b.ID, "A", eventNodeFailed, "d3-a-failed") },
		func() error { return sleepCtx(ctx, sr.scale.PollInterval*2) },
		func() error { return sr.assertBuildRunning(ctx, rep.baseURL, b.ID, "while branch 2 active") },
		func() error { return sr.publishMergedAndDeployed(ctx, b.ID, "d3", "C") },
		func() error { return sr.waitAllDispatches(ctx, "/d3/d") },
		func() error { return sr.publishMergedAndDeployed(ctx, b.ID, "d3", "D") },
		func() error { return sr.waitBuildStatus(ctx, rep.baseURL, b.ID, statusFailed) },
		func() error {
			return sr.assertNoDispatches("blocked dependent B was dispatched after A failed", "/d3/b")
		},
	)
	if err != nil {
		return "", 0, err
	}
	return "partial failure isolated while sibling branch completed", 3, nil
}

func (sr *suiteRunner) runD4(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "D4"); err != nil {
		return "", 0, err
	}

	midEntered := make(chan struct{}, 1)
	midRelease := make(chan struct{})
	defer close(midRelease)
	sr.cb.SetRule("/d4/mid-a", FaultRule{
		OnEntered: midEntered,
		Release:   midRelease,
	})

	rep1, err := sr.startReplica(ctx, "", "")
	if err != nil {
		return "", 0, err
	}
	restatePort := rep1.restatePort
	advertiseURL := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(restatePort))

	var b1 buildResp
	err = runSteps(
		func() error {
			var createErr error
			b1, createErr = sr.createBuild(ctx, rep1.baseURL, createBuildReq{
				Title: "d4-mid-kill",
				Nodes: []nodeSpec{
					{ID: "A", Kind: nodeKindCode, CallbackURL: sr.cb.URL() + "/d4/mid-a"},
					{ID: "B", Kind: nodeKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + "/d4/mid-b"},
				},
			})
			return createErr
		},
		func() error { return waitBarrier(ctx, midEntered, "mid-dispatch entry") },
	)
	if err != nil {
		sr.stopReplica(ctx, rep1)
		return "", 0, err
	}
	killQuietly(rep1.handle)
	sr.cb.ClearRule("/d4/mid-a")

	rep2, err := sr.startReplicaWithRestatePort(ctx, restatePort, advertiseURL)
	if err != nil {
		return "", 0, fmt.Errorf("restart after mid-dispatch kill: %w", err)
	}
	err = runSteps(
		func() error { return sr.waitAllDispatches(ctx, "/d4/mid-a") },
		func() error {
			attemptsMid := sr.cb.Attempts("/d4/mid-a")
			if len(attemptsMid) < 2 {
				return fmt.Errorf("expected pre-kill and post-kill attempts for A, got %d", len(attemptsMid))
			}
			return assertSameIdempotencyKey(attemptsMid)
		},
		func() error { return sr.publishNodeEvent(ctx, b1.ID, "A", eventNodeMerged, "d4-a-merged") },
		func() error { return sleepCtx(ctx, sr.scale.PostKillWait) },
	)
	if err != nil {
		sr.stopReplica(ctx, rep2)
		return "", 1, err
	}
	killQuietly(rep2.handle)

	rep3, err := sr.startReplicaWithRestatePort(ctx, restatePort, advertiseURL)
	if err != nil {
		return "", 1, fmt.Errorf("restart after post-event kill: %w", err)
	}
	err = runSteps(
		func() error { return sr.waitAllDispatches(ctx, "/d4/mid-b") },
		func() error { return sr.publishNodeEvent(ctx, b1.ID, "A", eventNodeDeployed, "d4-a-deployed") },
		func() error { return sr.publishMergedAndDeployed(ctx, b1.ID, "d4-b1", "B") },
		func() error { return sr.waitBuildStatus(ctx, rep3.baseURL, b1.ID, statusCompleted) },
		func() error { return assertSameIdempotencyKey(sr.cb.Attempts("/d4/mid-a")) },
		func() error { return assertSameIdempotencyKey(sr.cb.Attempts("/d4/mid-b")) },
	)
	if err != nil {
		sr.stopReplica(ctx, rep3)
		return "", 1, fmt.Errorf("converge build 1 after post-event kill: %w", err)
	}

	if err := sr.runD4Post200Kill(ctx, rep3, restatePort, advertiseURL); err != nil {
		return "", 2, err
	}
	return "SIGKILL mid-dispatch, post-event, and post-200 recovery verified", 4, nil
}

func (sr *suiteRunner) runD4Post200Kill(ctx context.Context, rep3 *runningReplica, restatePort int, advertiseURL string) error {
	postResponded := make(chan struct{}, 1)
	sr.cb.SetRule("/d4/post-a", FaultRule{OnResponded: postResponded})
	defer sr.cb.ClearRule("/d4/post-a")

	var b2 buildResp
	err := runSteps(
		func() error {
			var createErr error
			b2, createErr = sr.createBuild(ctx, rep3.baseURL, createBuildReq{
				Title: "d4-post-200-kill",
				Nodes: []nodeSpec{
					{ID: "A", Kind: nodeKindCode, CallbackURL: sr.cb.URL() + "/d4/post-a"},
					{ID: "B", Kind: nodeKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + "/d4/post-b"},
				},
			})
			return createErr
		},
		func() error { return waitBarrier(ctx, postResponded, "post-200 response") },
		func() error { return sleepCtx(ctx, sr.scale.PostKillWait) },
	)
	if err != nil {
		sr.stopReplica(ctx, rep3)
		return err
	}
	killQuietly(rep3.handle)
	sr.cb.ClearRule("/d4/post-a")

	rep4, err := sr.startReplicaWithRestatePort(ctx, restatePort, advertiseURL)
	if err != nil {
		return fmt.Errorf("restart after post-200 kill: %w", err)
	}
	defer sr.stopReplica(ctx, rep4)

	return runSteps(
		func() error { return sr.publishMergedAndDeployed(ctx, b2.ID, "d4-b2", "A") },
		func() error { return sr.waitAllDispatches(ctx, "/d4/post-b") },
		func() error { return sr.publishMergedAndDeployed(ctx, b2.ID, "d4-b2", "B") },
		func() error { return sr.waitBuildStatus(ctx, rep4.baseURL, b2.ID, statusCompleted) },
		func() error { return assertSameIdempotencyKey(sr.cb.Dispatches("/d4/post-a")) },
	)
}

func (sr *suiteRunner) runD5(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "D5"); err != nil {
		return "", 0, err
	}
	rep1, err := sr.startReplica(ctx, "", "")
	if err != nil {
		return "", 0, err
	}

	restatePort := rep1.restatePort
	advertiseURL := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(restatePort))

	var b buildResp
	err = runSteps(
		func() error {
			var createErr error
			b, createErr = sr.createBuild(ctx, rep1.baseURL, createBuildReq{
				Title: "d5-jetstream-chaos",
				Nodes: []nodeSpec{
					{ID: "A", Kind: nodeKindCode, CallbackURL: sr.cb.URL() + "/d5/a"},
					{ID: "B", Kind: nodeKindCode, CallbackURL: sr.cb.URL() + "/d5/b"},
					{ID: "C", Kind: nodeKindGate, CallbackURL: sr.cb.URL() + "/d5/c"},
				},
			})
			return createErr
		},
		func() error { return sr.waitAllDispatches(ctx, "/d5/a", "/d5/b", "/d5/c") },
	)
	sr.stopReplica(ctx, rep1)
	if err != nil {
		return "", 0, err
	}

	if pubErr := sr.publishD5ChaosEvents(ctx, b.ID); pubErr != nil {
		return "", 3, pubErr
	}

	rep2, err := sr.startReplicaWithRestatePort(ctx, restatePort, advertiseURL)
	if err != nil {
		return "", 3, fmt.Errorf("restart after downtime: %w", err)
	}
	defer sr.stopReplica(ctx, rep2)

	var got buildResp
	err = runSteps(
		func() error { return sr.waitBuildStatus(ctx, rep2.baseURL, b.ID, statusCompleted) },
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error {
			var getErr error
			got, getErr = sr.getBuild(ctx, rep2.baseURL, b.ID)
			return getErr
		},
		func() error {
			if got.Status != statusCompleted {
				return fmt.Errorf("build regressed after quiet window: got %q", got.Status)
			}
			nodeByID := make(map[string]string, len(got.Nodes))
			for _, n := range got.Nodes {
				nodeByID[n.ID] = n.Status
			}
			for id, want := range map[string]string{"A": statusDeployed, "B": statusDeployed, "C": statusCompleted} {
				if status, ok := nodeByID[id]; !ok || status != want {
					return fmt.Errorf("node %s expected status %q, got %q (present=%v)", id, want, status, ok)
				}
			}
			return nil
		},
	)
	if err != nil {
		return "", 3, err
	}
	return "downtime, duplicates, out-of-order, kind mismatch, and poison pills verified", 3, nil
}

func (sr *suiteRunner) publishD5ChaosEvents(ctx context.Context, buildID string) error {
	for range 3 {
		if err := sr.pub.Publish(ctx, sr.cfg.SubjectPrefix+"."+buildID+".node.merged", []byte(`{"bad_json":`)); err != nil {
			return err
		}
	}
	events := []struct {
		nodeID    string
		eventType string
		eventID   string
	}{
		{"A", eventNodeDeployed, "d5-a-deployed"},
		{"A", eventNodeDeployed, "d5-a-deployed"},
		{"A", eventNodeMerged, "d5-a-merged-late"},
		{"B", eventNodeCompleted, "d5-b-wrong-kind"},
		{"B", eventNodeMerged, "d5-b-merged"},
		{"B", eventNodeDeployed, "d5-b-deployed"},
		{"B", eventNodeDeployed, "d5-b-deployed"},
		{"C", eventNodeCompleted, "d5-c-completed"},
		{"C", eventNodeFailed, "d5-c-late-failed"},
	}
	for _, ev := range events {
		if err := sr.publishNodeEvent(ctx, buildID, ev.nodeID, ev.eventType, ev.eventID); err != nil {
			return err
		}
	}
	return nil
}

func (sr *suiteRunner) checkBuildIsolation(ctx context.Context, baseURL, slowBuildID, fastPath string) (int, error) {
	var dispatches int
	err := runSteps(
		func() error {
			opStart := time.Now()
			if _, err := sr.getBuild(ctx, baseURL, slowBuildID); err != nil {
				return fmt.Errorf("GET slow build: %w", err)
			}
			if err := sr.cancelBuild(ctx, baseURL, slowBuildID); err != nil {
				return fmt.Errorf("cancel slow build: %w", err)
			}
			if elapsed := time.Since(opStart); elapsed > sr.scale.IsolationMaxLatency {
				return fmt.Errorf("GET+cancel on slow build took %s (> %s)", elapsed, sr.scale.IsolationMaxLatency)
			}
			return nil
		},
		func() error {
			fastStart := time.Now()
			if _, err := sr.createBuild(ctx, baseURL, createBuildReq{
				Title: "d6-fast",
				Nodes: []nodeSpec{{ID: "B", Kind: nodeKindCode, CallbackURL: sr.cb.URL() + fastPath}},
			}); err != nil {
				return fmt.Errorf("create fast build: %w", err)
			}
			dels, err := sr.cb.WaitForDispatches(ctx, fastPath, 1)
			if err != nil {
				return fmt.Errorf("wait fast build dispatch: %w", err)
			}
			dispatches = len(dels)
			if elapsed := time.Since(fastStart); elapsed > sr.scale.IsolationMaxLatency {
				return fmt.Errorf("fast build dispatch took %s (> %s)", elapsed, sr.scale.IsolationMaxLatency)
			}
			return nil
		},
	)
	return dispatches, err
}

func (sr *suiteRunner) runD6(ctx context.Context) (string, int, error) {
	slowEntered := make(chan struct{}, 1)
	sr.cb.SetRule("/d6/slow", FaultRule{
		ResponseStatus: http.StatusServiceUnavailable,
		Delay:          sr.scale.SlowCallbackDelay,
		OnEntered:      slowEntered,
	})

	rep, err := sr.startReplica(ctx, "", "")
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	var total int
	err = runSteps(
		func() error {
			slowBuild, createErr := sr.createBuild(ctx, rep.baseURL, createBuildReq{
				Title: "d6-slow",
				Nodes: []nodeSpec{{ID: "A", Kind: nodeKindCode, CallbackURL: sr.cb.URL() + "/d6/slow"}},
			})
			if createErr != nil {
				return createErr
			}
			if waitErr := waitBarrier(ctx, slowEntered, "slow build dispatch entry"); waitErr != nil {
				return waitErr
			}
			n1, isoErr := sr.checkBuildIsolation(ctx, rep.baseURL, slowBuild.ID, "/d6/fast")
			total += n1
			return isoErr
		},
		func() error {
			backoffResponded := make(chan struct{}, 1)
			sr.cb.SetRule("/d6/backoff", FaultRule{
				ResponseStatus: http.StatusServiceUnavailable,
				OnResponded:    backoffResponded,
			})
			backoffBuild, createErr := sr.createBuild(ctx, rep.baseURL, createBuildReq{
				Title: "d6-backoff",
				Nodes: []nodeSpec{{ID: "A", Kind: nodeKindCode, CallbackURL: sr.cb.URL() + "/d6/backoff"}},
			})
			if createErr != nil {
				return createErr
			}
			if waitErr := waitBarrier(ctx, backoffResponded, "503 backoff response"); waitErr != nil {
				return waitErr
			}
			n2, isoErr := sr.checkBuildIsolation(ctx, rep.baseURL, backoffBuild.ID, "/d6/fast-backoff")
			total += n2
			return isoErr
		},
	)
	if err != nil {
		return "", total, err
	}
	return "non-blocking GET/cancel and concurrent build isolation verified", total, nil
}

func (sr *suiteRunner) runD7MidBackoffKill(ctx context.Context) (*runningReplica, error) {
	rep1, err := sr.startReplica(ctx, "", "")
	if err != nil {
		return nil, err
	}
	restatePort := rep1.restatePort
	advertiseURL := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(restatePort))

	err = runSteps(
		func() error {
			_, createErr := sr.createBuild(ctx, rep1.baseURL, createBuildReq{
				Title: "d7/d7/503",
				Nodes: []nodeSpec{{ID: "N", Kind: nodeKindCode, CallbackURL: sr.cb.URL() + "/d7/503"}},
			})
			return createErr
		},
		func() error {
			if _, waitErr := sr.cb.WaitForDispatches(ctx, "/d7/503", 2); waitErr != nil {
				return fmt.Errorf("wait 2nd 503 attempt before SIGKILL: %w", waitErr)
			}
			return nil
		},
	)
	if err != nil {
		sr.stopReplica(ctx, rep1)
		return nil, err
	}
	killQuietly(rep1.handle)

	rep, err := sr.startReplicaWithRestatePort(ctx, restatePort, advertiseURL)
	if err != nil {
		return nil, fmt.Errorf("restart after mid-backoff SIGKILL: %w", err)
	}
	return rep, nil
}

func (sr *suiteRunner) runD7(ctx context.Context) (string, int, error) {
	sr.cb.SetRule("/d7/503", FaultRule{
		StatusSequence: []int{
			http.StatusServiceUnavailable,
			http.StatusServiceUnavailable,
			http.StatusServiceUnavailable,
			http.StatusServiceUnavailable,
			http.StatusServiceUnavailable,
			http.StatusServiceUnavailable,
		},
		ResponseStatus: http.StatusOK,
	})
	sr.cb.SetRule("/d7/429", FaultRule{
		StatusSequence: []int{http.StatusTooManyRequests},
		ResponseStatus: http.StatusOK,
		RetryAfter:     sr.scale.RetryAfterSeconds,
	})
	sr.cb.SetRule("/d7/400", FaultRule{
		TerminalStatus: http.StatusBadRequest,
	})
	sr.cb.SetRule("/d7/hang", FaultRule{
		HangCount:      1,
		ResponseStatus: http.StatusOK,
	})

	rep, err := sr.runD7MidBackoffKill(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	var b400 buildResp
	for _, path := range []string{"/d7/429", "/d7/hang", "/d7/400"} {
		created, createErr := sr.createBuild(ctx, rep.baseURL, createBuildReq{
			Title: "d7" + path,
			Nodes: []nodeSpec{{ID: "N", Kind: nodeKindCode, CallbackURL: sr.cb.URL() + path}},
		})
		if createErr != nil {
			return "", 0, createErr
		}
		if path == "/d7/400" {
			b400 = created
		}
	}

	var total int
	err = runSteps(
		func() error {
			d503, waitErr := sr.cb.WaitForDispatches(ctx, "/d7/503", 7)
			if waitErr != nil {
				return fmt.Errorf("wait 503 retries across restart: %w", waitErr)
			}
			total += len(d503)
			return assertSameIdempotencyKey(d503)
		},
		func() error {
			d429, waitErr := sr.cb.WaitForDispatches(ctx, "/d7/429", 2)
			if waitErr != nil {
				return fmt.Errorf("wait 429 retry: %w", waitErr)
			}
			total += len(d429)
			if keyErr := assertSameIdempotencyKey(d429); keyErr != nil {
				return keyErr
			}
			if gap := d429[1].ReceivedAt.Sub(d429[0].ReceivedAt); gap < sr.scale.RetryAfterMinWait {
				return fmt.Errorf("429 retry gap %s < %s", gap, sr.scale.RetryAfterMinWait)
			}
			return nil
		},
		func() error {
			dHang, waitErr := sr.cb.WaitForDispatches(ctx, "/d7/hang", 1)
			if waitErr != nil {
				return fmt.Errorf("wait hang recovery: %w", waitErr)
			}
			total += len(dHang)
			attemptsHang := sr.cb.Attempts("/d7/hang")
			if len(attemptsHang) < 2 {
				return fmt.Errorf("expected hung attempt plus retry, got %d attempts", len(attemptsHang))
			}
			if keyErr := assertSameIdempotencyKey(attemptsHang); keyErr != nil {
				return keyErr
			}
			hangEnd := attemptsHang[0].CancelledAt
			if hangEnd.IsZero() {
				hangEnd = attemptsHang[1].ReceivedAt
			}
			if dur := hangEnd.Sub(attemptsHang[0].ReceivedAt); dur > sr.scale.HangTimeoutMaxWait {
				return fmt.Errorf("hang timeout %s > %s", dur, sr.scale.HangTimeoutMaxWait)
			}
			return nil
		},
		func() error {
			d400, waitErr := sr.cb.WaitForDispatchesQuiet(ctx, "/d7/400", 1, sr.scale.QuietWindow)
			if waitErr != nil {
				return fmt.Errorf("wait 400 terminal: %w", waitErr)
			}
			total += len(d400)
			if len(d400) != 1 {
				return fmt.Errorf("terminal 400 retried %d times", len(d400))
			}
			return sr.waitBuildStatus(ctx, rep.baseURL, b400.ID, statusFailed)
		},
	)
	if err != nil {
		return "", total, err
	}
	return "503/429/400/hang verified", total, nil
}

func (sr *suiteRunner) runD8(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "D8"); err != nil {
		return "", 0, err
	}

	var ports [2]int
	for i := range ports {
		p, portErr := AllocatePort(ctx)
		if portErr != nil {
			return "", 0, portErr
		}
		ports[i] = p
	}
	p1, p2 := ports[0], ports[1]
	targets := []string{
		"http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(p1)),
		"http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(p2)),
	}
	var (
		proxy *ReverseProxy
		err   error
	)
	if sr.cfg.AdvertiseHost != "127.0.0.1" && sr.cfg.AdvertiseHost != "localhost" {
		proxy, err = StartReverseProxyOnAddr(ctx, ":0", targets)
	} else {
		proxy, err = StartReverseProxy(ctx, targets)
	}
	if err != nil {
		return "", 0, err
	}
	defer closeQuietly(proxy)

	proxyAdvURL := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(proxy.Port()))
	var reps [2]*runningReplica
	defer func() {
		for _, r := range reps {
			if r != nil {
				sr.stopReplica(ctx, r)
			}
		}
	}()
	for i, p := range ports {
		r, startErr := sr.startReplicaWithRestatePort(ctx, p, proxyAdvURL)
		if startErr != nil {
			return "", 0, startErr
		}
		reps[i] = r
	}
	rep1, rep2 := reps[0], reps[1]

	count := sr.scale.D8BuildCount
	errs := make(chan error, count)
	var wg sync.WaitGroup
	for i := range count {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			baseURL := rep1.baseURL
			if idx%2 == 1 {
				baseURL = rep2.baseURL
			}
			if runErr := sr.runD8SingleBuild(ctx, baseURL, idx); runErr != nil {
				errs <- runErr
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			return "", 0, e
		}
	}
	return fmt.Sprintf("converged %d builds across 2 replicas", count), count * 2, nil
}

func (sr *suiteRunner) runD8SingleBuild(ctx context.Context, baseURL string, idx int) error {
	pathA := fmt.Sprintf("/d8/b%d/a", idx)
	pathB := fmt.Sprintf("/d8/b%d/b", idx)
	b, err := sr.createBuild(ctx, baseURL, createBuildReq{
		Title: fmt.Sprintf("d8-build-%d", idx),
		Nodes: []nodeSpec{
			{ID: "A", Kind: nodeKindCode, CallbackURL: sr.cb.URL() + pathA},
			{ID: "B", Kind: nodeKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + pathB},
		},
	})
	if err != nil {
		return fmt.Errorf("build %d create: %w", idx, err)
	}
	return runSteps(
		func() error {
			if _, waitErr := sr.cb.WaitForDispatches(ctx, pathA, 1); waitErr != nil {
				return fmt.Errorf("build %d wait A: %w", idx, waitErr)
			}
			return nil
		},
		func() error { return sr.publishMergedAndDeployed(ctx, b.ID, fmt.Sprintf("d8-%d", idx), "A") },
		func() error {
			if _, waitErr := sr.cb.WaitForDispatches(ctx, pathB, 1); waitErr != nil {
				return fmt.Errorf("build %d wait B: %w", idx, waitErr)
			}
			return nil
		},
		func() error { return sr.publishMergedAndDeployed(ctx, b.ID, fmt.Sprintf("d8-%d", idx), "B") },
		func() error { return sr.waitBuildStatus(ctx, baseURL, b.ID, statusCompleted) },
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error { return assertSameIdempotencyKey(sr.cb.Attempts(pathA)) },
		func() error { return assertSameIdempotencyKey(sr.cb.Attempts(pathB)) },
	)
}

func (sr *suiteRunner) runD9(ctx context.Context) (string, int, error) {
	raceRan := false
	if sr.cfg.WorkspaceDir != "" {
		if out, err := sr.cmdRunner.Run(ctx, sr.cfg.WorkspaceDir, "go", "test", "-race", "./..."); err != nil {
			return "", 0, fmt.Errorf("go test -race failed: %w (%s)", err, strings.TrimSpace(out))
		}
		raceRan = true
	}

	if sr.cfg.RestateReplayAdminURL == "" || sr.cfg.RestateReplayIngressURL == "" {
		if !raceRan {
			return "", 0, errors.New("D9 skipped: neither WorkspaceDir nor Restate replay endpoint is configured")
		}
		return "go test -race passed (replay skipped: endpoint not configured)", 0, nil
	}

	rep, err := sr.startReplica(ctx, sr.cfg.RestateReplayIngressURL, sr.cfg.RestateReplayAdminURL)
	if err != nil {
		return "", 0, fmt.Errorf("start replay replica: %w", err)
	}
	defer sr.stopReplica(ctx, rep)

	depCount, err := sr.countReplayDeployments(ctx, sr.cfg.RestateReplayAdminURL)
	if err != nil {
		return "", 0, err
	}
	if depCount == 0 {
		if !raceRan {
			return "", 0, errors.New("D9 skipped: WorkspaceDir not configured and no Restate deployment registered")
		}
		return "go test -race passed (replay skipped: no Restate deployment registered)", 0, nil
	}

	if busErr := sr.ensureEventBus(ctx, "D9"); busErr != nil {
		return "", 0, busErr
	}
	b, err := sr.createBuild(ctx, rep.baseURL, createBuildReq{
		Title: "d9-replay",
		Nodes: []nodeSpec{
			{ID: "A", Kind: nodeKindCode, CallbackURL: sr.cb.URL() + "/d9/a"},
			{ID: "B", Kind: nodeKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + "/d9/b"},
		},
	})
	if err != nil {
		return "", 0, err
	}
	err = runSteps(
		func() error { return sr.waitAllDispatches(ctx, "/d9/a") },
		func() error { return sr.publishMergedAndDeployed(ctx, b.ID, "d9", "A") },
		func() error { return sr.waitAllDispatches(ctx, "/d9/b") },
		func() error { return sr.publishMergedAndDeployed(ctx, b.ID, "d9", "B") },
		func() error { return sr.waitBuildStatus(ctx, rep.baseURL, b.ID, statusCompleted) },
	)
	if err != nil {
		return "", 0, err
	}
	if strings.Contains(rep.handle.Logs(), "RT0016") {
		return "", 2, errors.New("detected RT0016 non-determinism error during always-replay")
	}
	if !raceRan {
		return "", 2, errors.New("always-replay passed, but go test -race was skipped: WorkspaceDir not configured")
	}
	return "go test -race and always-replay passed", 2, nil
}

func (sr *suiteRunner) countReplayDeployments(ctx context.Context, adminURL string) (int, error) {
	var body struct {
		Deployments []json.RawMessage `json:"deployments"`
	}
	target := strings.TrimRight(adminURL, "/") + "/deployments"
	if err := sr.doJSON(ctx, http.MethodGet, target, nil, &body); err != nil {
		return 0, fmt.Errorf("query restate deployments: %w", err)
	}
	return len(body.Deployments), nil
}

func (sr *suiteRunner) createBuild(ctx context.Context, baseURL string, req createBuildReq) (buildResp, error) {
	var out buildResp
	if err := sr.doJSON(ctx, http.MethodPost, baseURL+"/v1/builds", req, &out); err != nil {
		return buildResp{}, err
	}
	return out, nil
}

func (sr *suiteRunner) getBuild(ctx context.Context, baseURL, id string) (buildResp, error) {
	var out buildResp
	if err := sr.doJSON(ctx, http.MethodGet, baseURL+"/v1/builds/"+id, nil, &out); err != nil {
		return buildResp{}, err
	}
	return out, nil
}

func (sr *suiteRunner) cancelBuild(ctx context.Context, baseURL, id string) error {
	return sr.doJSON(ctx, http.MethodPost, baseURL+"/v1/builds/"+id+"/cancel", nil, nil)
}

func (sr *suiteRunner) postVerdict(ctx context.Context, baseURL, buildID, nodeID, status, summary string) error {
	return sr.doJSON(ctx, http.MethodPost, baseURL+"/v1/builds/"+buildID+"/nodes/"+nodeID+"/verdict", verdictReq{
		Status:  status,
		Summary: summary,
	}, nil)
}

func (sr *suiteRunner) waitBuildStatus(ctx context.Context, baseURL, id, wantStatus string) error {
	ticker := time.NewTicker(sr.scale.PollInterval)
	defer ticker.Stop()
	var last buildResp
	for {
		got, err := sr.getBuild(ctx, baseURL, id)
		if err == nil {
			last = got
			if got.Status == wantStatus {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait build %s status %q (last %q): %w", id, wantStatus, last.Status, ctx.Err())
		case <-ticker.C:
		}
	}
}

func (sr *suiteRunner) publishNodeEvent(ctx context.Context, buildID, nodeID, eventType, eventID string) error {
	return sr.publishNodeEventWithDispatch(ctx, buildID, nodeID, eventType, eventID, "")
}

func (sr *suiteRunner) publishNodeEventWithDispatch(ctx context.Context, buildID, nodeID, eventType, eventID, dispatchID string) error {
	raw, err := json.Marshal(buildEvent{
		EventID:    buildID + ":" + eventID,
		BuildID:    buildID,
		NodeID:     nodeID,
		DispatchID: dispatchID,
		EventType:  eventType,
		OccurredAt: time.Now().UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		return err
	}
	return sr.pub.Publish(ctx, fmt.Sprintf("%s.%s.%s", sr.cfg.SubjectPrefix, buildID, eventType), raw)
}

func (sr *suiteRunner) doJSON(ctx context.Context, method, targetURL string, in, out any) error {
	status, respBytes, err := sr.doJSONStatus(ctx, method, targetURL, in)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("%s %s returned %d: %s", method, targetURL, status, strings.TrimSpace(string(respBytes)))
	}
	if out != nil && len(respBytes) > 0 {
		if err := json.Unmarshal(respBytes, out); err != nil {
			return err
		}
	}
	return nil
}

func (sr *suiteRunner) doJSONStatus(ctx context.Context, method, targetURL string, in any) (int, []byte, error) {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return 0, nil, err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, body)
	if err != nil {
		return 0, nil, err
	}
	if in != nil {
		req.Header.Set(headerContentType, mimeJSON)
	}
	resp, err := sr.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, respBytes, nil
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
