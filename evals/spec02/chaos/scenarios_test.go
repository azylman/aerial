package chaos

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
)

func fastScale() ScaleConfig {
	return ScaleConfig{
		PostKillWait:        5 * time.Millisecond,
		RetryAfterSeconds:   "0",
		RetryAfterMinWait:   10 * time.Millisecond,
		HangTimeoutMaxWait:  500 * time.Millisecond,
		SlowCallbackDelay:   80 * time.Millisecond,
		IsolationMaxLatency: 1 * time.Second,
		D8BuildCount:        6,
		QuietWindow:         30 * time.Millisecond,
		PollInterval:        10 * time.Millisecond,
		ScenarioTimeout:     10 * time.Second,
	}
}

type fakeCmdRunner struct {
	raceErr error
}

func (f *fakeCmdRunner) Run(_ context.Context, _, name string, args ...string) (string, error) {
	if name == "go" && len(args) > 0 && args[0] == "test" && f.raceErr != nil {
		return "race detected", f.raceErr
	}
	return "ok", nil
}

type memEvent struct {
	subject string
	payload []byte
}

type fakeForgeNode struct {
	id          string
	kind        string
	dependsOn   []string
	callbackURL string
	status      string // pending, running, merged, deployed, completed, failed, cancelled
	dispatched  bool
	removed     bool
}

type fakeForgeBuild struct {
	id     string
	title  string
	status string // running, completed, failed, cancelled
	nodes  map[string]*fakeForgeNode
	order  []string
}

type fakeForgeCluster struct {
	mu           sync.Mutex
	builds       map[string]*fakeForgeBuild
	seenEvents   map[string]bool
	pendingQueue []memEvent
	running      bool
	runCtx       context.Context
	runCancel    context.CancelFunc
	logs         string
	client       *http.Client
}

func newFakeForgeCluster() *fakeForgeCluster {
	return &fakeForgeCluster{
		builds:     make(map[string]*fakeForgeBuild),
		seenEvents: make(map[string]bool),
	}
}

func (*fakeForgeCluster) EnsureStream(_ context.Context) error { return nil }

func (c *fakeForgeCluster) Publish(_ context.Context, subject string, payload []byte) error {
	c.mu.Lock()
	if !c.running {
		c.pendingQueue = append(c.pendingQueue, memEvent{subject: subject, payload: append([]byte(nil), payload...)})
		c.mu.Unlock()
		return nil
	}
	c.mu.Unlock()
	c.applyRawEvent(payload)
	return nil
}

func (c *fakeForgeCluster) start() *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(c.handleHTTP))
	client := srv.Client()
	client.Timeout = 80 * time.Millisecond
	c.mu.Lock()
	c.client = client
	c.running = true
	c.runCtx, c.runCancel = context.WithCancel(context.Background())
	queued := c.pendingQueue
	c.pendingQueue = nil
	// Re-dispatch any running nodes that were interrupted by SIGKILL.
	var toRedispatch []*fakeForgeBuild
	for _, b := range c.builds {
		if b.status == statusRunning {
			toRedispatch = append(toRedispatch, b)
		}
	}
	c.mu.Unlock()

	for _, ev := range queued {
		c.applyRawEvent(ev.payload)
	}
	for _, b := range toRedispatch {
		c.redispatchRunningNodes(b)
	}
	return srv
}

func (c *fakeForgeCluster) stop() {
	c.mu.Lock()
	c.running = false
	cancel := c.runCancel
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (c *fakeForgeCluster) redispatchRunningNodes(b *fakeForgeBuild) {
	c.mu.Lock()
	var nodes []*fakeForgeNode
	for _, id := range b.order {
		n := b.nodes[id]
		if !n.removed && n.status == statusRunning {
			nodes = append(nodes, n)
		}
	}
	buildID := b.id
	c.mu.Unlock()
	for _, n := range nodes {
		go c.dispatchNode(buildID, n)
	}
}

func (c *fakeForgeCluster) handleHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/healthz":
		w.WriteHeader(http.StatusOK)
	case r.Method == http.MethodPost && r.URL.Path == "/v1/builds":
		c.handleCreateBuild(w, r)
	case strings.HasPrefix(r.URL.Path, "/v1/builds/"):
		c.handleBuildSubpath(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (c *fakeForgeCluster) handleCreateBuild(w http.ResponseWriter, r *http.Request) {
	var req createBuildReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if req.Title == "" || len(req.Nodes) == 0 {
		http.Error(w, "missing fields", http.StatusBadRequest)
		return
	}
	if err := validateDAG(req.Nodes); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	id := req.ID
	if id == "" {
		id = uuid.NewString()
	}
	b := &fakeForgeBuild{
		id:     id,
		title:  req.Title,
		status: statusRunning,
		nodes:  make(map[string]*fakeForgeNode, len(req.Nodes)),
		order:  make([]string, 0, len(req.Nodes)),
	}
	for _, ns := range req.Nodes {
		b.nodes[ns.ID] = &fakeForgeNode{
			id:          ns.ID,
			kind:        ns.Kind,
			dependsOn:   append([]string(nil), ns.DependsOn...),
			callbackURL: ns.CallbackURL,
			status:      "pending",
		}
		b.order = append(b.order, ns.ID)
	}

	c.mu.Lock()
	c.builds[id] = b
	ready := c.collectReadyLocked(b)
	resp := c.toBuildRespLocked(b)
	c.mu.Unlock()

	for _, n := range ready {
		go c.dispatchNode(id, n)
	}

	w.Header().Set(headerContentType, mimeJSON)
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(resp)
}

func (c *fakeForgeCluster) handleBuildSubpath(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/v1/builds/")
	parts := strings.Split(rest, "/")
	buildID := parts[0]

	c.mu.Lock()
	b, ok := c.builds[buildID]
	if !ok {
		c.mu.Unlock()
		http.NotFound(w, r)
		return
	}

	switch {
	case len(parts) == 1 && r.Method == http.MethodGet:
		resp := c.toBuildRespLocked(b)
		c.mu.Unlock()
		w.Header().Set(headerContentType, mimeJSON)
		_ = json.NewEncoder(w).Encode(resp)
	case len(parts) == 2 && parts[1] == "cancel" && r.Method == http.MethodPost:
		b.status = "cancelled"
		resp := c.toBuildRespLocked(b)
		c.mu.Unlock()
		w.Header().Set(headerContentType, mimeJSON)
		_ = json.NewEncoder(w).Encode(resp)
	case len(parts) == 2 && parts[1] == "nodes" && r.Method == http.MethodPost:
		c.handleAppendNodeLocked(w, r, b)
	case len(parts) == 3 && parts[1] == "nodes" && r.Method == http.MethodDelete:
		c.handleDeleteNodeLocked(w, b, parts[2])
	case len(parts) == 4 && parts[1] == "nodes" && parts[3] == "verdict" && r.Method == http.MethodPost:
		c.handleVerdictLocked(w, r, b, parts[2])
	default:
		c.mu.Unlock()
		http.NotFound(w, r)
	}
}

func (c *fakeForgeCluster) handleAppendNodeLocked(w http.ResponseWriter, r *http.Request, b *fakeForgeBuild) {
	var ns nodeSpec
	if err := json.NewDecoder(r.Body).Decode(&ns); err != nil {
		c.mu.Unlock()
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	b.nodes[ns.ID] = &fakeForgeNode{
		id:          ns.ID,
		kind:        ns.Kind,
		dependsOn:   append([]string(nil), ns.DependsOn...),
		callbackURL: ns.CallbackURL,
		status:      "pending",
	}
	b.order = append(b.order, ns.ID)
	ready := c.collectReadyLocked(b)
	resp := c.toBuildRespLocked(b)
	c.mu.Unlock()
	for _, n := range ready {
		go c.dispatchNode(b.id, n)
	}
	w.Header().Set(headerContentType, mimeJSON)
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(resp)
}

func (c *fakeForgeCluster) handleDeleteNodeLocked(w http.ResponseWriter, b *fakeForgeBuild, nodeID string) {
	n, exists := b.nodes[nodeID]
	if !exists || n.removed {
		c.mu.Unlock()
		http.NotFound(w, nil)
		return
	}
	if n.status != "pending" {
		c.mu.Unlock()
		http.Error(w, "not pending", http.StatusConflict)
		return
	}
	n.removed = true
	c.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (c *fakeForgeCluster) handleVerdictLocked(w http.ResponseWriter, r *http.Request, b *fakeForgeBuild, nodeID string) {
	n, exists := b.nodes[nodeID]
	if !exists {
		c.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	var vr verdictReq
	if err := json.NewDecoder(r.Body).Decode(&vr); err != nil {
		c.mu.Unlock()
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	n.status = vr.Status
	ready := c.collectReadyLocked(b)
	c.recomputeBuildStatusLocked(b)
	resp := c.toBuildRespLocked(b)
	c.mu.Unlock()
	for _, rn := range ready {
		go c.dispatchNode(b.id, rn)
	}
	w.Header().Set(headerContentType, mimeJSON)
	_ = json.NewEncoder(w).Encode(resp)
}

func (c *fakeForgeCluster) applyRawEvent(raw []byte) {
	var ev buildEvent
	if err := json.Unmarshal(raw, &ev); err != nil {
		return
	}
	c.mu.Lock()
	if ev.EventID != "" && c.seenEvents[ev.EventID] {
		c.mu.Unlock()
		return
	}
	if ev.EventID != "" {
		c.seenEvents[ev.EventID] = true
	}
	b, ok := c.builds[ev.BuildID]
	if !ok {
		c.mu.Unlock()
		return
	}
	n, ok := b.nodes[ev.NodeID]
	if !ok || n.removed {
		c.mu.Unlock()
		return
	}
	// Terminal immutability.
	if isTerminalNodeStatus(n.status) {
		c.mu.Unlock()
		return
	}
	applyNodeEvent(n, ev.EventType)
	ready := c.collectReadyLocked(b)
	c.recomputeBuildStatusLocked(b)
	c.mu.Unlock()

	for _, rn := range ready {
		go c.dispatchNode(ev.BuildID, rn)
	}
}

func isTerminalNodeStatus(s string) bool {
	return s == statusDeployed || s == statusCompleted || s == statusFailed || s == "cancelled"
}

func applyNodeEvent(n *fakeForgeNode, eventType string) {
	switch eventType {
	case eventNodeMerged:
		if n.kind == nodeKindCode && n.status != statusDeployed {
			n.status = "merged"
		}
	case eventNodeDeployed:
		if n.kind == nodeKindCode {
			n.status = statusDeployed
		}
	case eventNodeCompleted:
		if n.kind == nodeKindGate {
			n.status = statusCompleted
		}
	case eventNodeFailed:
		n.status = statusFailed
	}
}

func (c *fakeForgeCluster) collectReadyLocked(b *fakeForgeBuild) []*fakeForgeNode {
	if b.status != statusRunning {
		return nil
	}
	var ready []*fakeForgeNode
	for _, id := range b.order {
		n := b.nodes[id]
		if n.removed || n.status != "pending" || n.dispatched {
			continue
		}
		if c.depsMetLocked(b, n) {
			n.status = statusRunning
			n.dispatched = true
			ready = append(ready, n)
		}
	}
	return ready
}

func (*fakeForgeCluster) depsMetLocked(b *fakeForgeBuild, n *fakeForgeNode) bool {
	for _, depID := range n.dependsOn {
		dep := b.nodes[depID]
		if dep == nil || dep.removed {
			continue
		}
		if !depSatisfied(dep, n.kind) {
			return false
		}
	}
	return true
}

func depSatisfied(dep *fakeForgeNode, targetKind string) bool {
	if dep.status == statusFailed {
		return false
	}
	if dep.kind == nodeKindGate {
		return dep.status == statusCompleted
	}
	if targetKind == nodeKindGate {
		return dep.status == statusDeployed
	}
	return dep.status == "merged" || dep.status == statusDeployed
}

func (c *fakeForgeCluster) recomputeBuildStatusLocked(b *fakeForgeBuild) {
	if b.status != statusRunning {
		return
	}
	hasFailed := false
	hasActiveOrLaunchable := false
	for _, id := range b.order {
		n := b.nodes[id]
		if n.removed {
			continue
		}
		switch n.status {
		case statusFailed:
			hasFailed = true
		case statusRunning, "merged":
			hasActiveOrLaunchable = true
		case "pending":
			if !c.hasFailedAncestorLocked(b, n, make(map[string]bool)) {
				hasActiveOrLaunchable = true
			}
		}
	}
	if hasActiveOrLaunchable {
		return
	}
	if hasFailed {
		b.status = statusFailed
	} else {
		b.status = statusCompleted
	}
}

func (c *fakeForgeCluster) hasFailedAncestorLocked(b *fakeForgeBuild, n *fakeForgeNode, seen map[string]bool) bool {
	for _, depID := range n.dependsOn {
		if seen[depID] {
			continue
		}
		seen[depID] = true
		dep := b.nodes[depID]
		if dep == nil {
			continue
		}
		if dep.status == statusFailed || c.hasFailedAncestorLocked(b, dep, seen) {
			return true
		}
	}
	return false
}

func (*fakeForgeCluster) toBuildRespLocked(b *fakeForgeBuild) buildResp {
	out := buildResp{
		ID:     b.id,
		Title:  b.title,
		Status: b.status,
		Nodes:  make([]nodeState, 0, len(b.order)),
	}
	for _, id := range b.order {
		n := b.nodes[id]
		if n.removed {
			continue
		}
		out.Nodes = append(out.Nodes, nodeState{
			ID:        n.id,
			Kind:      n.kind,
			Status:    n.status,
			DependsOn: n.dependsOn,
		})
	}
	return out
}

func (c *fakeForgeCluster) dispatchNode(buildID string, n *fakeForgeNode) {
	idemKey := fmt.Sprintf("forge:%s:%s:1", buildID, n.id)
	payload, marshalErr := json.Marshal(DispatchPayload{
		DispatchID: idemKey,
		BuildID:    buildID,
		NodeID:     n.id,
		Kind:       n.kind,
	})
	if marshalErr != nil {
		return
	}
	for range 10 {
		c.mu.Lock()
		running := c.running
		runCtx := c.runCtx
		client := c.client
		b := c.builds[buildID]
		cancelled := b != nil && b.status == "cancelled"
		c.mu.Unlock()
		if !running || cancelled || runCtx == nil || client == nil {
			return
		}
		req, err := http.NewRequestWithContext(runCtx, http.MethodPost, n.callbackURL, bytes.NewReader(payload))
		if err != nil {
			return
		}
		req.Header.Set(headerContentType, mimeJSON)
		req.Header.Set(headerIdempotencyKey, idemKey)
		resp, err := client.Do(req)
		if err != nil {
			if !waitContext(runCtx, 15*time.Millisecond) {
				return
			}
			continue
		}
		retryAfter := resp.Header.Get(headerRetryAfter)
		status := resp.StatusCode
		_ = resp.Body.Close()

		if status >= 200 && status < 300 {
			return
		}
		if status == http.StatusBadRequest {
			c.mu.Lock()
			n.status = statusFailed
			c.recomputeBuildStatusLocked(b)
			c.mu.Unlock()
			return
		}
		delay := 15 * time.Millisecond
		if status == http.StatusTooManyRequests {
			if sec, convErr := strconv.Atoi(retryAfter); convErr == nil && sec > 0 {
				delay = time.Duration(sec) * time.Second
			} else {
				delay = 20 * time.Millisecond
			}
		}
		if !waitContext(runCtx, delay) {
			return
		}
	}
}

func validateDAG(nodes []nodeSpec) error {
	seen := make(map[string]nodeSpec, len(nodes))
	for _, n := range nodes {
		if n.ID == "" {
			return errors.New("empty node id")
		}
		if _, dup := seen[n.ID]; dup {
			return errors.New("duplicate node id")
		}
		u, err := url.Parse(n.CallbackURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("invalid callback_url")
		}
		seen[n.ID] = n
	}
	for _, n := range nodes {
		for _, dep := range n.DependsOn {
			if dep == n.ID {
				return errors.New("self dependency")
			}
			if _, ok := seen[dep]; !ok {
				return errors.New("unknown dependency")
			}
		}
	}
	if hasCycle(seen, nodes) {
		return errors.New("cycle detected")
	}
	return nil
}

func hasCycle(seen map[string]nodeSpec, nodes []nodeSpec) bool {
	state := make(map[string]int, len(nodes))
	var visit func(string) bool
	visit = func(id string) bool {
		if state[id] == 1 {
			return true
		}
		if state[id] == 2 {
			return false
		}
		state[id] = 1
		if slices.ContainsFunc(seen[id].DependsOn, visit) {
			return true
		}
		state[id] = 2
		return false
	}
	for _, n := range nodes {
		if visit(n.ID) {
			return true
		}
	}
	return false
}

type fakeHandle struct {
	srv     *httptest.Server
	cluster *fakeForgeCluster
	pid     int
	restate string
	stopped atomic.Bool
}

func (h *fakeHandle) PID() int { return h.pid }
func (h *fakeHandle) Kill() error {
	if h.stopped.CompareAndSwap(false, true) {
		h.cluster.stop()
		h.srv.CloseClientConnections()
		h.srv.Close()
	}
	return nil
}

func (h *fakeHandle) Stop(_ context.Context) error { return h.Kill() }
func (*fakeHandle) Wait() error                    { return nil }
func (h *fakeHandle) Logs() string                 { return h.cluster.logs }
func (h *fakeHandle) BaseURL() string              { return h.srv.URL }
func (h *fakeHandle) RestateURL() string           { return h.restate }

func TestRunSuiteFullPass(t *testing.T) {
	t.Parallel()

	cluster := newFakeForgeCluster()
	var pidCounter atomic.Int32

	replayAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/deployments" {
			w.Header().Set(headerContentType, mimeJSON)
			_, _ = w.Write([]byte(`{"deployments":[{"id":"dep-1"}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer replayAdmin.Close()

	report := RunSuite(t.Context(), SuiteConfig{
		WorkspaceDir:            t.TempDir(),
		BinaryPath:              "/tmp/fake-forge",
		RestateReplayIngressURL: replayAdmin.URL,
		RestateReplayAdminURL:   replayAdmin.URL,
		CmdRunner:               &fakeCmdRunner{},
		Publisher:               cluster,
		Scale:                   fastScale(),
		StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			srv := cluster.start()
			return &fakeHandle{
				srv:     srv,
				cluster: cluster,
				pid:     int(pidCounter.Add(1)),
				restate: cfg.RestateAdvertiseURL,
			}, nil
		},
	})

	require.True(t, report.Passed, report.Summary())
	require.Equal(t, 9, report.PassedCount)
	require.Equal(t, 0, report.FailedCount)
	require.Contains(t, report.Summary(), "Forge Chaos Suite: passed=true (9/9)")
}

func TestRunSuiteInitFailureAndSummary(t *testing.T) {
	t.Parallel()

	report := RunSuite(t.Context(), SuiteConfig{})
	require.False(t, report.Passed)
	require.Equal(t, 1, report.FailedCount)
	require.Equal(t, "INIT", report.Scenarios[0].ID)
	require.Contains(t, report.Summary(), "[FAIL] INIT")
}

func TestAssertSameIdempotencyKey(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		recs    []DispatchRecord
		wantErr bool
	}{
		{name: "empty", recs: nil, wantErr: true},
		{name: "empty_key", recs: []DispatchRecord{{IdempotencyKey: ""}}, wantErr: true},
		{name: "mismatch", recs: []DispatchRecord{{IdempotencyKey: "k1"}, {IdempotencyKey: "k2"}}, wantErr: true},
		{name: "matching", recs: []DispatchRecord{{IdempotencyKey: "k1"}, {IdempotencyKey: "k1"}}, wantErr: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := assertSameIdempotencyKey(tc.recs)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

type errPublisher struct {
	ensureErr  error
	publishErr error
}

func (e errPublisher) EnsureStream(_ context.Context) error                { return e.ensureErr }
func (e errPublisher) Publish(_ context.Context, _ string, _ []byte) error { return e.publishErr }

func TestScaleConfigDefaultsAndHelpers(t *testing.T) {
	t.Parallel()

	d := (ScaleConfig{}).withDefaults()
	require.Equal(t, 10*time.Millisecond, d.PostKillWait)
	require.Equal(t, "2", d.RetryAfterSeconds)
	require.Equal(t, 1500*time.Millisecond, d.RetryAfterMinWait)
	require.Equal(t, 25*time.Second, d.HangTimeoutMaxWait)
	require.Equal(t, 15*time.Second, d.SlowCallbackDelay)
	require.Equal(t, 2*time.Second, d.IsolationMaxLatency)
	require.Equal(t, 20, d.D8BuildCount)
	require.Equal(t, 2*time.Second, d.QuietWindow)
	require.Equal(t, 50*time.Millisecond, d.PollInterval)
	require.Equal(t, 120*time.Second, d.ScenarioTimeout)

	// natsEventPublisher error paths against unreachable URL and success path with mock jsClient.
	pub := &natsEventPublisher{natsURL: "nats://127.0.0.1:1"}
	require.Error(t, pub.EnsureStream(t.Context()))
	require.Error(t, pub.Publish(t.Context(), "builds.x.node.merged", []byte(`{}`)))

	okPub := &natsEventPublisher{
		natsURL: "nats://mock",
		dialJS: func(string) (jsClient, func(), error) {
			return fakeJSClient{}, func() {}, nil
		},
	}
	require.NoError(t, okPub.EnsureStream(t.Context()))
	require.NoError(t, okPub.Publish(t.Context(), "builds.x.node.merged", []byte(`{}`)))

	// waitBarrier cancelled context.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.Error(t, waitBarrier(ctx, make(chan struct{}), "cancelled"))
}

func TestRunSuiteFailurePaths(t *testing.T) {
	t.Parallel()

	t.Run("start_process_error", func(t *testing.T) {
		t.Parallel()
		report := RunSuite(t.Context(), SuiteConfig{
			BinaryPath: "/tmp/fake-forge",
			Publisher:  errPublisher{},
			Scale:      fastScale(),
			StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
				return nil, errors.New("boom start")
			},
		})
		require.False(t, report.Passed)
		require.Equal(t, 8, report.FailedCount) // D1-D8 fail, D9 passes (no workspace/replay)
	})

	t.Run("ensure_stream_error_and_race_error", func(t *testing.T) {
		t.Parallel()
		report := RunSuite(t.Context(), SuiteConfig{
			WorkspaceDir: t.TempDir(),
			BinaryPath:   "/tmp/fake-forge",
			CmdRunner:    &fakeCmdRunner{raceErr: errors.New("race fail")},
			Publisher:    errPublisher{ensureErr: errors.New("nats down")},
			Scale:        fastScale(),
			StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
				return nil, errors.New("start fail")
			},
		})
		require.False(t, report.Passed)
		require.Equal(t, 9, report.FailedCount)
	})

	t.Run("d9_no_deployments_and_rt0016", func(t *testing.T) {
		t.Parallel()
		emptyAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set(headerContentType, mimeJSON)
			_, _ = w.Write([]byte(`{"deployments":[]}`))
		}))
		defer emptyAdmin.Close()

		cluster := newFakeForgeCluster()
		sr, err := newSuiteRunner(t.Context(), SuiteConfig{
			BinaryPath:              "/tmp/fake-forge",
			RestateReplayIngressURL: emptyAdmin.URL,
			RestateReplayAdminURL:   emptyAdmin.URL,
			Publisher:               cluster,
			Scale:                   fastScale(),
			StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
				return &fakeHandle{srv: cluster.start(), cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
			},
		})
		require.NoError(t, err)
		defer closeQuietly(sr.cb)

		detail, _, runErr := sr.runD9(t.Context())
		require.NoError(t, runErr)
		require.Contains(t, detail, "no Restate deployment")

		// Now test RT0016 detection.
		cluster.logs = "ERROR RT0016 non-determinism detected"
		depAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set(headerContentType, mimeJSON)
			_, _ = w.Write([]byte(`{"deployments":[{"id":"d1"}]}`))
		}))
		defer depAdmin.Close()
		sr.cfg.RestateReplayAdminURL = depAdmin.URL
		sr.cfg.RestateReplayIngressURL = depAdmin.URL

		_, _, runErr = sr.runD9(t.Context())
		require.Error(t, runErr)
		require.Contains(t, runErr.Error(), "RT0016")
	})

	t.Run("ensure_event_bus_nil_publisher", func(t *testing.T) {
		t.Parallel()
		sr, err := newSuiteRunner(t.Context(), SuiteConfig{
			BinaryPath: "/tmp/fake-forge",
			Scale:      fastScale(),
		})
		require.NoError(t, err)
		defer closeQuietly(sr.cb)
		require.Error(t, sr.ensureEventBus(t.Context(), "D1"))
	})
}

func TestScenarioHTTPAndTimeoutErrors(t *testing.T) {
	t.Parallel()

	t.Run("http_500_fails_all_build_scenarios", func(t *testing.T) {
		t.Parallel()
		errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "internal error", http.StatusInternalServerError)
		}))
		defer errSrv.Close()

		report := RunSuite(t.Context(), SuiteConfig{
			BinaryPath: "/tmp/fake-forge",
			Publisher:  errPublisher{},
			Scale:      fastScale(),
			StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
				return &fakeHandle{srv: errSrv, cluster: newFakeForgeCluster(), restate: cfg.RestateAdvertiseURL}, nil
			},
		})
		require.False(t, report.Passed)
		require.Equal(t, 8, report.FailedCount)
	})

	t.Run("publish_errors_and_timeouts", func(t *testing.T) {
		t.Parallel()
		badJSONSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == "/v1/builds/bad-json":
				_, _ = w.Write([]byte(`{not-json`))
			case r.URL.Path == "/v1/builds/still-running":
				w.Header().Set(headerContentType, mimeJSON)
				_, _ = w.Write([]byte(`{"id":"still-running","status":"running"}`))
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/nodes"):
				w.WriteHeader(http.StatusInternalServerError)
			case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/nodes/C"):
				w.WriteHeader(http.StatusInternalServerError)
			case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/nodes/A"):
				w.WriteHeader(http.StatusOK)
			default:
				w.WriteHeader(http.StatusOK)
			}
		}))
		defer badJSONSrv.Close()

		sr, err := newSuiteRunner(t.Context(), SuiteConfig{
			BinaryPath: "/tmp/fake-forge",
			Publisher:  errPublisher{publishErr: errors.New("nats pub fail")},
			Scale:      fastScale(),
		})
		require.NoError(t, err)
		defer closeQuietly(sr.cb)

		require.Error(t, sr.publishMergedAndDeployed(t.Context(), "b1", "p", "A"))
		require.Error(t, sr.publishD5ChaosEvents(t.Context(), "b1"))
		require.Error(t, sr.verifyDynamicMutations(t.Context(), badJSONSrv.URL, "b1"))

		var out buildResp
		require.Error(t, sr.doJSON(t.Context(), http.MethodGet, badJSONSrv.URL+"/v1/builds/bad-json", nil, &out))

		shortCtx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
		defer cancel()
		_, waitErr := sr.waitBuildStatus(shortCtx, badJSONSrv.URL, "still-running", statusCompleted)
		require.Error(t, waitErr)

		_, isoErr := sr.checkBuildIsolation(shortCtx, badJSONSrv.URL, "still-running", "/iso/timeout")
		require.Error(t, isoErr)
	})

	t.Run("silent_server_triggers_wait_timeouts", func(t *testing.T) {
		t.Parallel()
		sc := fastScale()
		sc.ScenarioTimeout = 35 * time.Millisecond
		report := RunSuite(t.Context(), SuiteConfig{
			BinaryPath: "/tmp/fake-forge",
			Publisher:  errPublisher{},
			Scale:      sc,
			StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodPost && r.URL.Path == "/v1/builds" {
						w.Header().Set(headerContentType, mimeJSON)
						w.WriteHeader(http.StatusCreated)
						_, _ = w.Write([]byte(`{"id":"silent-1","status":"running"}`))
						return
					}
					w.WriteHeader(http.StatusOK)
				}))
				return &fakeHandle{srv: srv, cluster: newFakeForgeCluster(), restate: cfg.RestateAdvertiseURL}, nil
			},
		})
		require.False(t, report.Passed)
		require.GreaterOrEqual(t, report.FailedCount, 8)
	})
}

func sendTestDispatch(ctx context.Context, client *http.Client, targetURL, key string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, strings.NewReader(`{}`))
	if err != nil {
		return
	}
	req.Header.Set(headerIdempotencyKey, key)
	resp, err := client.Do(req)
	if err != nil {
		return
	}
	_ = resp.Body.Close()
}

func newStubBuildServer(ctx context.Context, cbURL string, client *http.Client, buildID string, paths []string, getResp string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(headerContentType, mimeJSON)
		if r.Method == http.MethodPost && r.URL.Path == "/v1/builds" {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"` + buildID + `","status":"running"}`))
			for _, p := range paths {
				sendTestDispatch(ctx, client, cbURL+p, "k-"+p)
			}
			return
		}
		_, _ = w.Write([]byte(getResp))
	}))
}

func newFailOnThirdPostProxy(realSrv *httptest.Server, postCount *atomic.Int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/builds" && postCount.Add(1) >= 3 {
			http.Error(w, "phase2 boom", http.StatusInternalServerError)
			return
		}
		req, reqErr := http.NewRequestWithContext(r.Context(), r.Method, realSrv.URL+r.URL.RequestURI(), r.Body)
		if reqErr != nil {
			http.Error(w, reqErr.Error(), http.StatusInternalServerError)
			return
		}
		req.Header = r.Header.Clone()
		resp, doErr := realSrv.Client().Do(req)
		if doErr != nil {
			http.Error(w, doErr.Error(), http.StatusBadGateway)
			return
		}
		defer func() { _ = resp.Body.Close() }()
		w.WriteHeader(resp.StatusCode)
		var buf bytes.Buffer
		if _, readErr := buf.ReadFrom(resp.Body); readErr != nil {
			return
		}
		_, _ = w.Write(buf.Bytes())
	}))
}

func TestGraderCatchesBuggyImplementations(t *testing.T) {
	t.Parallel()

	t.Run("publish_empty_event_id_and_count_deployments_err", func(t *testing.T) {
		t.Parallel()
		errAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "down", http.StatusInternalServerError)
		}))
		defer errAdmin.Close()

		sr, err := newSuiteRunner(t.Context(), SuiteConfig{
			BinaryPath: "/tmp/fake-forge",
			Publisher:  errPublisher{},
			Scale:      fastScale(),
		})
		require.NoError(t, err)
		defer closeQuietly(sr.cb)

		require.NoError(t, sr.publishNodeEvent(t.Context(), "b1", "A", eventNodeMerged, ""))
		_, depErr := sr.countReplayDeployments(t.Context(), errAdmin.URL)
		require.Error(t, depErr)
	})

	t.Run("d5_regressed_node_status_fails", func(t *testing.T) {
		t.Parallel()
		cluster := newFakeForgeCluster()
		sr, err := newSuiteRunner(t.Context(), SuiteConfig{
			BinaryPath: "/tmp/fake-forge",
			Publisher:  cluster,
			Scale:      fastScale(),
		})
		require.NoError(t, err)
		defer closeQuietly(sr.cb)

		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		sr.starter = func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			srv := newStubBuildServer(ctx, sr.cb.URL(), sr.client, "b-regress", []string{"/d5/a", "/d5/b", "/d5/c"},
				`{"id":"b-regress","status":"completed","nodes":[{"id":"A","kind":"code","status":"merged"}]}`)
			return &fakeHandle{srv: srv, cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
		}
		_, _, runErr := sr.runD5(ctx)
		require.Error(t, runErr)
	})

	t.Run("d1_and_d3_premature_completion_fails", func(t *testing.T) {
		t.Parallel()
		cluster := newFakeForgeCluster()
		sr, err := newSuiteRunner(t.Context(), SuiteConfig{
			BinaryPath: "/tmp/fake-forge",
			Publisher:  cluster,
			Scale:      fastScale(),
		})
		require.NoError(t, err)
		defer closeQuietly(sr.cb)

		prematureSrv := newStubBuildServer(t.Context(), sr.cb.URL(), sr.client, "b-prem", []string{"/d1/a", "/d1/b", "/d3/a", "/d3/c"}, `{"id":"b-prem","status":"failed"}`)
		defer prematureSrv.Close()

		sr.starter = func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			return &fakeHandle{srv: prematureSrv, cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
		}
		_, _, errD1 := sr.runD1(t.Context())
		require.Error(t, errD1)
		_, _, errD3 := sr.runD3(t.Context())
		require.Error(t, errD3)
	})
}

func TestGraderCatchesThresholdAndRestartFailures(t *testing.T) {
	t.Parallel()

	t.Run("d6_d7_threshold_failures_and_cleanup_errors", func(t *testing.T) {
		t.Parallel()
		cluster := newFakeForgeCluster()
		sc := fastScale()
		sc.RetryAfterMinWait = 10 * time.Second
		sc.IsolationMaxLatency = 1 * time.Nanosecond
		sr, err := newSuiteRunner(t.Context(), SuiteConfig{
			BinaryPath: "/tmp/fake-forge",
			Publisher:  cluster,
			Scale:      sc,
			StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
				return &fakeHandle{srv: cluster.start(), cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
			},
		})
		require.NoError(t, err)
		defer closeQuietly(sr.cb)

		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		_, _, errD6 := sr.runD6(ctx)
		require.Error(t, errD6)

		_, _, errD7 := sr.runD7(ctx)
		require.Error(t, errD7)
		require.Contains(t, errD7.Error(), "429 retry gap")

		// Exercise closeQuietly / killQuietly / stopReplica error branches.
		closeQuietly(errCloser{})
		killQuietly(errHandle{})
		sr.stopReplica(ctx, &runningReplica{handle: errHandle{}})
	})

	t.Run("d7_hang_timeout_and_d4_d8_restart_errors", func(t *testing.T) {
		t.Parallel()
		cluster := newFakeForgeCluster()
		sc := fastScale()
		sc.HangTimeoutMaxWait = 1 * time.Nanosecond
		sr, err := newSuiteRunner(t.Context(), SuiteConfig{
			BinaryPath:    "/tmp/fake-forge",
			AdvertiseHost: "0.0.0.0",
			Publisher:     cluster,
			Scale:         sc,
			StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
				return &fakeHandle{srv: cluster.start(), cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
			},
		})
		require.NoError(t, err)
		defer closeQuietly(sr.cb)

		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		_, _, errD7 := sr.runD7(ctx)
		require.Error(t, errD7)
		require.Contains(t, errD7.Error(), "hang retry gap")

		// Fail on 2nd replica start for D4 and D8.
		for _, failOn := range []int32{2, 3, 4} {
			var starts atomic.Int32
			sr.starter = func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
				if starts.Add(1) == failOn {
					return nil, errors.New("restart boom")
				}
				return &fakeHandle{srv: cluster.start(), cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
			}
			_, _, errD4 := sr.runD4(ctx)
			require.Error(t, errD4)
		}

		var d8Starts atomic.Int32
		sr.starter = func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			if d8Starts.Add(1) == 2 {
				return nil, errors.New("rep2 boom")
			}
			return &fakeHandle{srv: cluster.start(), cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
		}
		_, _, errD8 := sr.runD8(ctx)
		require.Error(t, errD8)
	})
}

func TestGraderCatchesMutationAndReplayFailures(t *testing.T) {
	t.Parallel()

	t.Run("remaining_branch_coverage", func(t *testing.T) {
		t.Parallel()
		// 1. newSuiteRunner with NATSURL set (auto-creates natsEventPublisher).
		srNats, err := newSuiteRunner(t.Context(), SuiteConfig{
			BinaryPath: "/tmp/fake-forge",
			NATSURL:    "nats://127.0.0.1:1",
			Scale:      fastScale(),
		})
		require.NoError(t, err)
		closeQuietly(srNats.cb)

		// 2. verifyDynamicMutations: step 2 fails (delete C), then step 3 fails (delete A returns 200).
		var failStep atomic.Int32
		failStep.Store(2)
		mutSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/nodes"):
				w.WriteHeader(http.StatusCreated)
			case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/nodes/C"):
				if failStep.Load() == 2 {
					w.WriteHeader(http.StatusInternalServerError)
				} else {
					w.WriteHeader(http.StatusNoContent)
				}
			case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/nodes/A"):
				w.WriteHeader(http.StatusOK)
			case r.Method == http.MethodGet:
				w.Header().Set(headerContentType, mimeJSON)
				_, _ = w.Write([]byte(`{"id":"b1","status":"running"}`))
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/cancel"):
				w.WriteHeader(http.StatusInternalServerError)
			default:
				w.WriteHeader(http.StatusOK)
			}
		}))
		defer mutSrv.Close()

		sr, err := newSuiteRunner(t.Context(), SuiteConfig{
			BinaryPath: "/tmp/fake-forge",
			Publisher:  errPublisher{},
			Scale:      fastScale(),
		})
		require.NoError(t, err)
		defer closeQuietly(sr.cb)

		require.Error(t, sr.verifyDynamicMutations(t.Context(), mutSrv.URL, "b1"))
		failStep.Store(3)
		require.Error(t, sr.verifyDynamicMutations(t.Context(), mutSrv.URL, "b1"))
		_, isoErr := sr.checkBuildIsolation(t.Context(), mutSrv.URL, "b1", "/iso/cancel-fail")
		require.Error(t, isoErr)

		// 3. runD9 startReplica error and countReplayDeployments error.
		sr.cfg.RestateReplayAdminURL = mutSrv.URL
		sr.cfg.RestateReplayIngressURL = mutSrv.URL
		sr.starter = func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
			return nil, errors.New("replay start fail")
		}
		_, _, errD9 := sr.runD9(t.Context())
		require.Error(t, errD9)

		errAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer errAdmin.Close()
		sr.cfg.RestateReplayAdminURL = errAdmin.URL
		sr.starter = func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			return &fakeHandle{srv: httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			})), cluster: newFakeForgeCluster(), restate: cfg.RestateAdvertiseURL}, nil
		}
		_, _, errD9 = sr.runD9(t.Context())
		require.Error(t, errD9)

		// 4. runD4Post200Kill error path when createBuild fails.
		repErr := &runningReplica{handle: errHandle{}, baseURL: errAdmin.URL}
		require.Error(t, sr.runD4Post200Kill(t.Context(), repErr, 12345, "http://127.0.0.1:12345"))

		// 5. doJSONStatus invalid URL and unmarshalable body.
		_, _, urlErr := sr.doJSONStatus(t.Context(), http.MethodGet, "://bad-url", nil)
		require.Error(t, urlErr)
		_, _, marshalErr := sr.doJSONStatus(t.Context(), http.MethodPost, mutSrv.URL, make(chan int))
		require.Error(t, marshalErr)

		// 6. publishD5ChaosEvents fails on 4th publish (valid event loop).
		sr.pub = &failAfterNPublisher{failOn: 4}
		require.Error(t, sr.publishD5ChaosEvents(t.Context(), "b1"))
	})

	t.Run("preseeded_spurious_dispatches_fail_d1_d2_d3_d7", func(t *testing.T) {
		t.Parallel()
		cluster := newFakeForgeCluster()
		sr, err := newSuiteRunner(t.Context(), SuiteConfig{
			BinaryPath: "/tmp/fake-forge",
			Publisher:  cluster,
			Scale:      fastScale(),
			StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
				return &fakeHandle{srv: cluster.start(), cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
			},
		})
		require.NoError(t, err)
		defer closeQuietly(sr.cb)

		// Pre-record spurious dispatches so D1, D2, D3, D7 catch them.
		for _, p := range []string{"/d1/d", "/d2/c", "/d3/b", "/d7/400"} {
			sendTestDispatch(t.Context(), sr.client, sr.cb.URL()+p, "spurious-"+p)
		}

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		_, _, errD1 := sr.runD1(ctx)
		require.Error(t, errD1)
		_, _, errD2 := sr.runD2(ctx)
		require.Error(t, errD2)
		_, _, errD3 := sr.runD3(ctx)
		require.Error(t, errD3)
		_, _, errD7 := sr.runD7(ctx)
		require.Error(t, errD7)
	})
}

func TestGraderCatchesD5D6D7D9Errors(t *testing.T) {
	t.Parallel()

	t.Run("d5_d6_d7_d9_additional_error_branches", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()

		// D5: publishD5ChaosEvents fails after A/B/C dispatch.
		cluster := newFakeForgeCluster()
		sr, err := newSuiteRunner(ctx, SuiteConfig{
			BinaryPath: "/tmp/fake-forge",
			Publisher:  errPublisher{publishErr: errors.New("pub boom")},
			Scale:      fastScale(),
			StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
				return &fakeHandle{srv: cluster.start(), cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
			},
		})
		require.NoError(t, err)
		defer closeQuietly(sr.cb)
		_, _, errD5 := sr.runD5(ctx)
		require.Error(t, errD5)

		// D5: restart fails on 2nd StartProcess call.
		var d5Starts atomic.Int32
		sr.pub = cluster
		sr.starter = func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			if d5Starts.Add(1) == 2 {
				return nil, errors.New("d5 restart fail")
			}
			return &fakeHandle{srv: cluster.start(), cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
		}
		_, _, errD5 = sr.runD5(ctx)
		require.Error(t, errD5)

		// D6: Phase 1 succeeds, Phase 2 fails (3rd POST /v1/builds returns 500).
		var postCount atomic.Int32
		sr6, err := newSuiteRunner(ctx, SuiteConfig{
			BinaryPath: "/tmp/fake-forge",
			Publisher:  cluster,
			Scale:      fastScale(),
			StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
				proxySrv := newFailOnThirdPostProxy(cluster.start(), &postCount)
				return &fakeHandle{srv: proxySrv, cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
			},
		})
		require.NoError(t, err)
		defer closeQuietly(sr6.cb)
		_, _, errD6 := sr6.runD6(ctx)
		require.Error(t, errD6)

		// D9: ensureEventBus fails when replay deployment is registered.
		depAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set(headerContentType, mimeJSON)
			_, _ = w.Write([]byte(`{"deployments":[{"id":"d1"}]}`))
		}))
		defer depAdmin.Close()
		sr9, err := newSuiteRunner(ctx, SuiteConfig{
			BinaryPath:              "/tmp/fake-forge",
			RestateReplayAdminURL:   depAdmin.URL,
			RestateReplayIngressURL: depAdmin.URL,
			Publisher:               errPublisher{ensureErr: errors.New("nats down")},
			Scale:                   fastScale(),
			StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
				return &fakeHandle{srv: cluster.start(), cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
			},
		})
		require.NoError(t, err)
		defer closeQuietly(sr9.cb)
		_, _, errD9 := sr9.runD9(ctx)
		require.Error(t, errD9)
	})
}

func TestGraderCatchesD7D8D9EdgeErrors(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	cluster := newFakeForgeCluster()
	depAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(headerContentType, mimeJSON)
		_, _ = w.Write([]byte(`{"deployments":[{"id":"d1"}]}`))
	}))
	defer depAdmin.Close()

	// D7: mismatched idempotency key on /d7/429 and /d7/hang.
	for _, badPath := range []string{"/d7/429", "/d7/hang"} {
		sr7, err7 := newSuiteRunner(ctx, SuiteConfig{
			BinaryPath: "/tmp/fake-forge", Publisher: cluster, Scale: fastScale(),
			StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
				return &fakeHandle{srv: cluster.start(), cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
			},
		})
		require.NoError(t, err7)
		sendTestDispatch(ctx, sr7.client, sr7.cb.URL()+badPath, "wrong-key")
		_, _, runErr7 := sr7.runD7(ctx)
		require.Error(t, runErr7)
		closeQuietly(sr7.cb)
	}

	// checkBuildIsolation: GET+cancel pass, fast build dispatch exceeds IsolationMaxLatency.
	srIso, errIso := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/tmp/fake-forge",
		Publisher:  cluster,
		Scale:      fastScale(),
	})
	require.NoError(t, errIso)
	defer closeQuietly(srIso.cb)
	srIso.cb.SetRule("/iso/slow-fast", FaultRule{Delay: 25 * time.Millisecond})
	srIso.scale.IsolationMaxLatency = 15 * time.Millisecond
	fastSrv := cluster.start()
	defer fastSrv.Close()
	bIso, createIsoErr := srIso.createBuild(ctx, fastSrv.URL, createBuildReq{
		Title: "iso-b",
		Nodes: []nodeSpec{{ID: "A", Kind: nodeKindCode, CallbackURL: srIso.cb.URL() + "/iso/a"}},
	})
	require.NoError(t, createIsoErr)
	_, isoLatencyErr := srIso.checkBuildIsolation(ctx, fastSrv.URL, bIso.ID, "/iso/slow-fast")
	require.Error(t, isoLatencyErr)

	// verifyInvalidBuilds and assertBuildRunning request failures against unreachable URL.
	require.Error(t, srIso.verifyInvalidBuilds(ctx, "http://127.0.0.1:1"))
	require.Error(t, srIso.assertBuildRunning(ctx, "http://127.0.0.1:1", "b1", "unreachable"))

	// runD9 createBuild failure when replay deployment is registered.
	sr9Bad, err9Bad := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/tmp/fake-forge", RestateReplayAdminURL: depAdmin.URL, RestateReplayIngressURL: depAdmin.URL,
		Publisher: cluster, Scale: fastScale(),
		StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "d9 create fail", http.StatusInternalServerError)
			}))
			return &fakeHandle{srv: errSrv, cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
		},
	})
	require.NoError(t, err9Bad)
	defer closeQuietly(sr9Bad.cb)
	_, _, errD9Create := sr9Bad.runD9(ctx)
	require.Error(t, errD9Create)

	// runD8SingleBuild wait B timeout.
	shortCtx, shortCancel := context.WithTimeout(ctx, 25*time.Millisecond)
	defer shortCancel()
	noBSrv := newStubBuildServer(ctx, srIso.cb.URL(), srIso.client, "b-nob", []string{"/d8/b99/a"}, `{}`)
	defer noBSrv.Close()
	require.Error(t, srIso.runD8SingleBuild(shortCtx, noBSrv.URL, 99))
	require.Error(t, srIso.runD8SingleBuild(shortCtx, "http://127.0.0.1:1", 100))

	// runD7: 4th build (b400) create fails.
	var d7Posts atomic.Int32
	sr7Create, err7Create := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/tmp/fake-forge", Publisher: cluster, Scale: fastScale(),
		StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost && r.URL.Path == "/v1/builds" && d7Posts.Add(1) == 4 {
					http.Error(w, "4th fail", http.StatusInternalServerError)
					return
				}
				w.Header().Set(headerContentType, mimeJSON)
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{"id":"d7-x","status":"running"}`))
			}))
			return &fakeHandle{srv: srv, cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
		},
	})
	require.NoError(t, err7Create)
	defer closeQuietly(sr7Create.cb)
	_, _, errD7Create := sr7Create.runD7(ctx)
	require.Error(t, errD7Create)

	// runD7: hang has only 1 attempt (pre-seeded 200 before rule).
	sr7Hang, err7Hang := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/tmp/fake-forge", Publisher: cluster, Scale: fastScale(),
		StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			return &fakeHandle{srv: cluster.start(), cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
		},
	})
	require.NoError(t, err7Hang)
	defer closeQuietly(sr7Hang.cb)
	sendTestDispatch(ctx, sr7Hang.client, sr7Hang.cb.URL()+"/d7/hang", "single-attempt")
	_, _, errD7Hang := sr7Hang.runD7(ctx)
	require.Error(t, errD7Hang)
}

type fakeJSClient struct{}

func (fakeJSClient) CreateOrUpdateStream(_ context.Context, _ jetstream.StreamConfig) (jetstream.Stream, error) {
	return nil, nil
}

func (fakeJSClient) Publish(_ context.Context, _ string, _ []byte, _ ...jetstream.PublishOpt) (*jetstream.PubAck, error) {
	return nil, nil
}

type failAfterNPublisher struct {
	count  atomic.Int32
	failOn int32
}

func (*failAfterNPublisher) EnsureStream(_ context.Context) error { return nil }
func (f *failAfterNPublisher) Publish(_ context.Context, _ string, _ []byte) error {
	if f.count.Add(1) >= f.failOn {
		return errors.New("publish limit reached")
	}
	return nil
}

type errCloser struct{}

func (errCloser) Close() error { return errors.New("close err") }

type errHandle struct{}

func (errHandle) PID() int                     { return 1 }
func (errHandle) Kill() error                  { return errors.New("kill err") }
func (errHandle) Stop(_ context.Context) error { return errors.New("stop err") }
func (errHandle) Wait() error                  { return nil }
func (errHandle) Logs() string                 { return "" }
func (errHandle) BaseURL() string              { return "" }
func (errHandle) RestateURL() string           { return "" }
