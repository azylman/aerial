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
	listOut string
}

func (f *fakeCmdRunner) Run(_ context.Context, _, name string, args ...string) (string, error) {
	if name == "go" && len(args) > 0 && args[0] == "list" && f.listOut != "" {
		return f.listOut, nil
	}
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
	attempt     int
	dispatchID  string
}

type fakeForgeBuild struct {
	id     string
	title  string
	status string // running, completed, failed, cancelled
	nodes  map[string]*fakeForgeNode
	order  []string
}

type fakeForgeCluster struct {
	mu              sync.Mutex
	builds          map[string]*fakeForgeBuild
	seenEvents      map[string]bool
	pendingQueue    []memEvent
	running         bool
	runCtx          context.Context
	runCancel       context.CancelFunc
	logs            string
	client          *http.Client
	dispatchTimeout time.Duration
	retryBackoff    time.Duration
	gateOnMerged    bool
	skipFencing     bool
	allowResurrect  bool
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
	timeout := c.dispatchTimeout
	if timeout == 0 {
		timeout = 80 * time.Millisecond
	}
	client.Timeout = timeout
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
	case len(parts) == 4 && parts[1] == "nodes" && r.Method == http.MethodPost:
		c.handleNodeActionLocked(w, r, b, parts[2], parts[3])
	default:
		c.mu.Unlock()
		http.NotFound(w, r)
	}
}

func (c *fakeForgeCluster) handleNodeActionLocked(w http.ResponseWriter, r *http.Request, b *fakeForgeBuild, nodeID, action string) {
	switch action {
	case "verdict":
		c.handleVerdictLocked(w, r, b, nodeID)
	case "retry":
		c.handleRetryNodeLocked(w, r, b, nodeID)
	default:
		c.mu.Unlock()
		http.NotFound(w, r)
	}
}

func (c *fakeForgeCluster) handleRetryNodeLocked(w http.ResponseWriter, r *http.Request, b *fakeForgeBuild, nodeID string) {
	if b.status != statusRunning {
		c.mu.Unlock()
		http.Error(w, "build not running", http.StatusConflict)
		return
	}
	n, exists := b.nodes[nodeID]
	if !exists || n.removed {
		c.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	if n.status != statusFailed && n.status != statusRunning {
		c.mu.Unlock()
		http.Error(w, "node not retryable", http.StatusConflict)
		return
	}
	n.attempt++
	n.dispatchID = fmt.Sprintf("forge:%s:%s:%d", b.id, n.id, n.attempt)
	n.status = statusRunning
	resp := c.toBuildRespLocked(b)
	c.mu.Unlock()
	go c.dispatchNode(b.id, n)
	w.Header().Set(headerContentType, mimeJSON)
	_ = json.NewEncoder(w).Encode(resp)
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
	if !ok || (b.status == statusCancelled && !c.allowResurrect) {
		c.mu.Unlock()
		return
	}
	n, ok := b.nodes[ev.NodeID]
	if !ok || n.removed {
		c.mu.Unlock()
		return
	}
	// Stale-attempt fencing when dispatch_id is provided.
	if !c.skipFencing && ev.DispatchID != "" && n.dispatchID != "" && ev.DispatchID != n.dispatchID {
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
	if b.status != statusRunning && !c.allowResurrect {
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
			if n.attempt == 0 {
				n.attempt = 1
			}
			n.dispatchID = fmt.Sprintf("forge:%s:%s:%d", b.id, n.id, n.attempt)
			ready = append(ready, n)
		}
	}
	return ready
}

func (c *fakeForgeCluster) depsMetLocked(b *fakeForgeBuild, n *fakeForgeNode) bool {
	for _, depID := range n.dependsOn {
		dep := b.nodes[depID]
		if dep == nil || dep.removed {
			continue
		}
		if !depSatisfied(dep, n.kind, c.gateOnMerged) {
			return false
		}
	}
	return true
}

func depSatisfied(dep *fakeForgeNode, targetKind string, gateOnMerged bool) bool {
	if dep.status == statusFailed {
		return false
	}
	if dep.kind == nodeKindGate {
		return dep.status == statusCompleted
	}
	if targetKind == nodeKindGate && !gateOnMerged {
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
	c.mu.Lock()
	idemKey := n.dispatchID
	c.mu.Unlock()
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
		cancelled := b != nil && b.status == "cancelled" && !c.allowResurrect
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
			backoff := c.retryBackoff
			if backoff == 0 {
				backoff = 15 * time.Millisecond
			}
			if !waitContext(runCtx, backoff) {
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
		if !waitContext(runCtx, dispatchRetryDelay(status, retryAfter)) {
			return
		}
	}
}

func dispatchRetryDelay(status int, retryAfter string) time.Duration {
	if status != http.StatusTooManyRequests {
		return 15 * time.Millisecond
	}
	if sec, convErr := strconv.Atoi(retryAfter); convErr == nil && sec > 0 {
		return time.Duration(sec) * time.Second
	}
	return 20 * time.Millisecond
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
	require.Equal(t, 11, report.PassedCount)
	require.Equal(t, 0, report.FailedCount)
	require.Contains(t, report.Summary(), "Forge Chaos Suite: passed=true (11/11)")
}

func TestRunSuiteInitFailureAndSummary(t *testing.T) {
	t.Parallel()

	report := RunSuite(t.Context(), SuiteConfig{})
	require.False(t, report.Passed)
	require.Equal(t, 1, report.FailedCount)
	require.Equal(t, "INIT", report.Scenarios[0].ID)
	require.Contains(t, report.Summary(), "[FAIL] INIT")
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
	require.Positive(t, d.PostKillWait)
	require.NotEmpty(t, d.RetryAfterSeconds)
	require.Positive(t, d.RetryAfterMinWait)
	require.Positive(t, d.HangTimeoutMaxWait)
	require.Positive(t, d.SlowCallbackDelay)
	require.Positive(t, d.IsolationMaxLatency)
	require.Greater(t, d.SlowCallbackDelay, d.IsolationMaxLatency)
	require.Positive(t, d.D8BuildCount)
	require.Positive(t, d.QuietWindow)
	require.Positive(t, d.PollInterval)
	require.Greater(t, d.QuietWindow, d.PollInterval)
	require.Greater(t, d.ScenarioTimeout, d.HangTimeoutMaxWait)

	custom := ScaleConfig{
		PostKillWait:        7 * time.Millisecond,
		RetryAfterSeconds:   "5",
		RetryAfterMinWait:   3 * time.Second,
		HangTimeoutMaxWait:  12 * time.Second,
		SlowCallbackDelay:   9 * time.Second,
		IsolationMaxLatency: 1 * time.Second,
		D8BuildCount:        4,
		QuietWindow:         500 * time.Millisecond,
		PollInterval:        15 * time.Millisecond,
		ScenarioTimeout:     45 * time.Second,
	}
	require.Equal(t, custom, custom.withDefaults())

	// natsEventPublisher error paths against unreachable URL and success path with mock jsClient.
	pub := &natsEventPublisher{natsURL: "nats://127.0.0.1:1"}
	require.Error(t, pub.EnsureStream(t.Context()))
	require.Error(t, pub.Publish(t.Context(), "builds.x.node.merged", []byte(`{}`)))

	var fakeJS fakeJSClient
	var closedCount int
	okPub := &natsEventPublisher{
		natsURL: "nats://mock",
		dialJS: func(url string) (jsClient, func(), error) {
			require.Equal(t, "nats://mock", url)
			return &fakeJS, func() { closedCount++ }, nil
		},
	}
	require.NoError(t, okPub.EnsureStream(t.Context()))
	require.Equal(t, 1, fakeJS.ensureCalls)
	require.Equal(t, buildEventsStream, fakeJS.streamCfg.Name)
	require.Equal(t, []string{"builds.>"}, fakeJS.streamCfg.Subjects)

	require.NoError(t, okPub.Publish(t.Context(), "builds.x.node.merged", []byte(`{"ok":true}`)))
	require.Equal(t, 1, fakeJS.pubCalls)
	require.Equal(t, "builds.x.node.merged", fakeJS.pubSubject)
	require.Equal(t, `{"ok":true}`, string(fakeJS.pubPayload))
	require.Equal(t, 2, closedCount)

	var customJS fakeJSClient
	var customClosed int
	customPub := &natsEventPublisher{
		natsURL:       "nats://custom",
		streamName:    "CUSTOM_EVENTS",
		subjectPrefix: "forge.events",
		dialJS: func(url string) (jsClient, func(), error) {
			require.Equal(t, "nats://custom", url)
			return &customJS, func() { customClosed++ }, nil
		},
	}
	require.NoError(t, customPub.EnsureStream(t.Context()))
	require.Equal(t, "CUSTOM_EVENTS", customJS.streamCfg.Name)
	require.Equal(t, []string{"forge.events.>"}, customJS.streamCfg.Subjects)
	require.Equal(t, 1, customClosed)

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
		require.Equal(t, 11, report.FailedCount) // D1-D8, D10-D11 fail on start, D9 fails because neither workspace nor replay is configured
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
		require.Equal(t, 11, report.FailedCount)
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
			WorkspaceDir:            t.TempDir(),
			BinaryPath:              "/tmp/fake-forge",
			RestateReplayIngressURL: emptyAdmin.URL,
			RestateReplayAdminURL:   emptyAdmin.URL,
			CmdRunner:               &fakeCmdRunner{},
			Publisher:               cluster,
			Scale:                   fastScale(),
			StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
				return &fakeHandle{srv: cluster.start(), cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
			},
		})
		require.NoError(t, err)
		defer closeQuietly(sr.cb)

		_, _, runErr := sr.runD9(t.Context())
		require.ErrorContains(t, runErr, "no Restate deployment registered on always-replay server")

		// Process separation gate: single binary built from workspace must fail when Restate is provisioned.
		depAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set(headerContentType, mimeJSON)
			_, _ = w.Write([]byte(`{"deployments":[{"id":"d1"}]}`))
		}))
		defer depAdmin.Close()

		srSep, sepErr := newSuiteRunner(t.Context(), SuiteConfig{
			WorkspaceDir:            t.TempDir(),
			RestateReplayIngressURL: depAdmin.URL,
			RestateReplayAdminURL:   depAdmin.URL,
			CmdRunner:               &fakeCmdRunner{listOut: "main example.com/forge/cmd/forge\n"},
			Publisher:               cluster,
			Scale:                   fastScale(),
			StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
				return &fakeHandle{srv: cluster.start(), cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
			},
		})
		require.NoError(t, sepErr)
		defer closeQuietly(srSep.cb)
		_, _, runErr = srSep.runD9(t.Context())
		require.ErrorContains(t, runErr, "process separation required")

		// Now test RT0016 detection.
		sr.cfg.WorkspaceDir = ""
		cluster.logs = "ERROR RT0016 non-determinism detected"
		sr.cfg.RestateReplayAdminURL = depAdmin.URL
		sr.cfg.RestateReplayIngressURL = depAdmin.URL

		_, _, runErr = sr.runD9(t.Context())
		require.Error(t, runErr)
		require.Contains(t, runErr.Error(), "RT0016")

		// Even when always-replay succeeds with clean logs, D9 must fail if WorkspaceDir is unset (race test skipped).
		cluster.logs = ""
		_, _, noWorkspaceErr := sr.runD9(t.Context())
		require.ErrorContains(t, noWorkspaceErr, "go test -race was skipped")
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
		require.Equal(t, 11, report.FailedCount)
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
			case r.Method == http.MethodPost && r.URL.Path == "/v1/builds":
				w.Header().Set(headerContentType, mimeJSON)
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{"id":"fast-nodispatch","status":"running"}`))
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/nodes"):
				w.WriteHeader(http.StatusInternalServerError)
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
		require.Error(t, sr.waitBuildStatus(shortCtx, badJSONSrv.URL, "still-running", statusCompleted))

		// Explicit GET-error path on checkBuildIsolation.
		_, isoGetErr := sr.checkBuildIsolation(t.Context(), "http://127.0.0.1:1", "still-running", "/iso/get-fail")
		require.ErrorContains(t, isoGetErr, "GET slow build")

		// Fresh live context where GET, cancel, and create succeed, but no fast-build dispatch arrives.
		isoCtx, isoCancel := context.WithTimeout(t.Context(), 35*time.Millisecond)
		defer isoCancel()
		_, isoWaitErr := sr.checkBuildIsolation(isoCtx, badJSONSrv.URL, "still-running", "/iso/timeout")
		require.ErrorContains(t, isoWaitErr, "wait fast build dispatch")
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

	t.Run("count_deployments_err", func(t *testing.T) {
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

		_, depErr := sr.countReplayDeployments(t.Context(), errAdmin.URL)
		require.ErrorContains(t, depErr, "query restate deployments")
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
				`{"id":"b-regress","status":"completed","nodes":[{"id":"A","kind":"code","status":"merged"},{"id":"B","kind":"code","status":"deployed"},{"id":"C","kind":"gate","status":"completed"}]}`)
			return &fakeHandle{srv: srv, cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
		}
		_, _, runErr := sr.runD5(ctx)
		require.ErrorContains(t, runErr, "node A expected status")
	})

	t.Run("d1_and_d3_premature_completion_fails", func(t *testing.T) {
		t.Parallel()
		clusterD1 := newFakeForgeCluster()
		srD1, err := newSuiteRunner(t.Context(), SuiteConfig{
			BinaryPath: "/tmp/fake-forge",
			Publisher:  clusterD1,
			Scale:      fastScale(),
		})
		require.NoError(t, err)
		defer closeQuietly(srD1.cb)
		var verdictPosted atomic.Bool
		realD1 := clusterD1.start()
		defer realD1.Close()
		premD1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && verdictPosted.Load() {
				w.Header().Set(headerContentType, mimeJSON)
				_, _ = w.Write([]byte(`{"id":"b-prem-d1","status":"completed"}`))
				return
			}
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/verdict") {
				verdictPosted.Store(true)
			}
			clusterD1.handleHTTP(w, r)
		}))
		defer premD1.Close()
		srD1.starter = func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			return &fakeHandle{srv: premD1, cluster: clusterD1, restate: cfg.RestateAdvertiseURL}, nil
		}
		_, _, errD1 := srD1.runD1(t.Context())
		require.ErrorContains(t, errD1, "while A only merged")

		clusterD3 := newFakeForgeCluster()
		srD3, err := newSuiteRunner(t.Context(), SuiteConfig{
			BinaryPath: "/tmp/fake-forge",
			Publisher:  clusterD3,
			Scale:      fastScale(),
		})
		require.NoError(t, err)
		defer closeQuietly(srD3.cb)
		premD3 := newStubBuildServer(t.Context(), srD3.cb.URL(), srD3.client, "b-prem-d3", []string{"/d3/a", "/d3/c"}, `{"id":"b-prem","status":"failed"}`)
		defer premD3.Close()
		srD3.starter = func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			return &fakeHandle{srv: premD3, cluster: clusterD3, restate: cfg.RestateAdvertiseURL}, nil
		}
		_, _, errD3 := srD3.runD3(t.Context())
		require.ErrorContains(t, errD3, "expected build running")
	})
}

func TestGraderCatchesThresholdAndRestartFailures(t *testing.T) {
	t.Parallel()

	t.Run("d6_d7_threshold_failures", func(t *testing.T) {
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
		require.ErrorContains(t, errD6, "GET+cancel on slow build took")

		_, _, errD7 := sr.runD7(ctx)
		require.ErrorContains(t, errD7, "429 retry gap")
	})

	t.Run("d7_hang_measures_cancellation_not_retry_arrival", func(t *testing.T) {
		t.Parallel()
		// Client cancels hung request at 25ms, then sleeps 75ms backoff before retrying (~100ms gap).
		// With 60ms limit: cancellation (25ms) <= 60ms so D7 must pass even though retry arrival (~100ms) > 60ms.
		passCluster := newFakeForgeCluster()
		passCluster.dispatchTimeout = 25 * time.Millisecond
		passCluster.retryBackoff = 75 * time.Millisecond
		scPass := fastScale()
		scPass.HangTimeoutMaxWait = 60 * time.Millisecond
		srPass, err := newSuiteRunner(t.Context(), SuiteConfig{
			BinaryPath: "/tmp/fake-forge",
			Publisher:  passCluster,
			Scale:      scPass,
			StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
				return &fakeHandle{srv: passCluster.start(), cluster: passCluster, restate: cfg.RestateAdvertiseURL}, nil
			},
		})
		require.NoError(t, err)
		defer closeQuietly(srPass.cb)

		ctxPass, cancelPass := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancelPass()
		_, _, errPass := srPass.runD7(ctxPass)
		require.NoError(t, errPass)

		// With 5ms limit: cancellation (25ms) > 5ms so D7 must fail with hang timeout.
		failCluster := newFakeForgeCluster()
		failCluster.dispatchTimeout = 25 * time.Millisecond
		failCluster.retryBackoff = 10 * time.Millisecond
		scFail := fastScale()
		scFail.HangTimeoutMaxWait = 5 * time.Millisecond
		srFail, err := newSuiteRunner(t.Context(), SuiteConfig{
			BinaryPath: "/tmp/fake-forge",
			Publisher:  failCluster,
			Scale:      scFail,
			StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
				return &fakeHandle{srv: failCluster.start(), cluster: failCluster, restate: cfg.RestateAdvertiseURL}, nil
			},
		})
		require.NoError(t, err)
		defer closeQuietly(srFail.cb)

		ctxFail, cancelFail := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancelFail()
		_, _, errFail := srFail.runD7(ctxFail)
		require.ErrorContains(t, errFail, "hang timeout")
	})

	t.Run("d4_and_d8_restart_errors", func(t *testing.T) {
		t.Parallel()
		for _, failOn := range []int32{2, 3, 4} {
			cluster := newFakeForgeCluster()
			var starts atomic.Int32
			sr, err := newSuiteRunner(t.Context(), SuiteConfig{
				BinaryPath:    "/tmp/fake-forge",
				AdvertiseHost: "0.0.0.0",
				Publisher:     cluster,
				Scale:         fastScale(),
				StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
					if starts.Add(1) == failOn {
						return nil, errors.New("restart boom")
					}
					return &fakeHandle{srv: cluster.start(), cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
				},
			})
			require.NoError(t, err)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			_, _, errD4 := sr.runD4(ctx)
			cancel()
			closeQuietly(sr.cb)
			require.ErrorContains(t, errD4, "restart boom")
		}

		cluster := newFakeForgeCluster()
		var d8Starts atomic.Int32
		sr, err := newSuiteRunner(t.Context(), SuiteConfig{
			BinaryPath:    "/tmp/fake-forge",
			AdvertiseHost: "0.0.0.0",
			Publisher:     cluster,
			Scale:         fastScale(),
			StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
				if d8Starts.Add(1) == 2 {
					return nil, errors.New("rep2 boom")
				}
				return &fakeHandle{srv: cluster.start(), cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
			},
		})
		require.NoError(t, err)
		defer closeQuietly(sr.cb)
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		_, _, errD8 := sr.runD8(ctx)
		require.ErrorContains(t, errD8, "rep2 boom")
	})

	t.Run("d8_catches_late_mismatched_idempotency_key", func(t *testing.T) {
		t.Parallel()
		cluster := newFakeForgeCluster()
		sc := fastScale()
		sc.QuietWindow = 60 * time.Millisecond
		sr, err := newSuiteRunner(t.Context(), SuiteConfig{
			BinaryPath: "/tmp/fake-forge",
			Publisher:  cluster,
			Scale:      sc,
		})
		require.NoError(t, err)
		defer closeQuietly(sr.cb)

		srv := cluster.start()
		defer srv.Close()

		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()

		// Inject a late dispatch with a different Idempotency-Key after the first dispatch for /d8/b0/a arrives.
		go func() {
			if _, waitErr := sr.cb.WaitForDispatches(ctx, "/d8/b0/a", 1); waitErr == nil {
				sendTestDispatch(ctx, sr.client, sr.cb.URL()+"/d8/b0/a", "late-different-key")
			}
		}()

		errD8 := sr.runD8SingleBuild(ctx, srv.URL, 0)
		require.ErrorContains(t, errD8, "Idempotency-Key mismatch")
	})
}

func TestGraderCatchesMutationAndReplayFailures(t *testing.T) {
	t.Parallel()

	t.Run("remaining_branch_coverage", func(t *testing.T) {
		t.Parallel()
		// 1. newSuiteRunner with NATSURL set (auto-creates natsEventPublisher with configured wiring).
		srNats, err := newSuiteRunner(t.Context(), SuiteConfig{
			BinaryPath:    "/tmp/fake-forge",
			NATSURL:       "nats://127.0.0.1:4222",
			StreamName:    "CUSTOM_EVENTS",
			SubjectPrefix: "forge.events",
			Scale:         fastScale(),
		})
		require.NoError(t, err)
		natsPub, ok := srNats.pub.(*natsEventPublisher)
		require.True(t, ok)
		require.Equal(t, "nats://127.0.0.1:4222", natsPub.natsURL)
		require.Equal(t, "CUSTOM_EVENTS", natsPub.streamName)
		require.Equal(t, "forge.events", natsPub.subjectPrefix)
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

		require.ErrorContains(t, sr.verifyDynamicMutations(t.Context(), mutSrv.URL, "b1"), "delete pending node C failed")
		failStep.Store(3)
		require.ErrorContains(t, sr.verifyDynamicMutations(t.Context(), mutSrv.URL, "b1"), "delete running node A expected 409/412")
		_, isoErr := sr.checkBuildIsolation(t.Context(), mutSrv.URL, "b1", "/iso/cancel-fail")
		require.ErrorContains(t, isoErr, "500")

		// 3. runD9 startReplica error and countReplayDeployments error.
		sr.cfg.RestateReplayAdminURL = mutSrv.URL
		sr.cfg.RestateReplayIngressURL = mutSrv.URL
		sr.starter = func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
			return nil, errors.New("replay start fail")
		}
		_, _, errD9 := sr.runD9(t.Context())
		require.ErrorContains(t, errD9, "replay start fail")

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
		require.ErrorContains(t, errD9, "query restate deployments")

		// 4. runD4Post200Kill error path when createBuild fails.
		repErr := &runningReplica{handle: errHandle{}, baseURL: errAdmin.URL}
		require.ErrorContains(t, sr.runD4Post200Kill(t.Context(), repErr, 12345, "http://127.0.0.1:12345"), "500")

		// 5. doJSONStatus invalid URL and unmarshalable body.
		_, _, urlErr := sr.doJSONStatus(t.Context(), http.MethodGet, "://bad-url", nil)
		require.ErrorContains(t, urlErr, "missing protocol scheme")
		_, _, marshalErr := sr.doJSONStatus(t.Context(), http.MethodPost, mutSrv.URL, make(chan int))
		require.ErrorContains(t, marshalErr, "unsupported type")

		// 6. publishD5ChaosEvents fails on 4th publish (valid event loop).
		sr.pub = &failAfterNPublisher{failOn: 4}
		require.ErrorContains(t, sr.publishD5ChaosEvents(t.Context(), "b1"), "publish limit reached")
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
		require.ErrorContains(t, errD1, "downstream nodes dispatched")
		_, _, errD2 := sr.runD2(ctx)
		require.ErrorContains(t, errD2, "removed pending node C was dispatched")
		_, _, errD3 := sr.runD3(ctx)
		require.ErrorContains(t, errD3, "blocked dependent B was dispatched")
		_, _, errD7 := sr.runD7(ctx)
		require.ErrorContains(t, errD7, "terminal 400 retried")
	})
}
