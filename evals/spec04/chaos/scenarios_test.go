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
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func fastScale() ScaleConfig {
	return ScaleConfig{
		PostKillWait:             5 * time.Millisecond,
		CrashRecoveryMaxWait:     2 * time.Second,
		RetryAfterSeconds:        "0",
		RetryAfterMinWait:        10 * time.Millisecond,
		StatusOutageFailures:     10,
		Dispatch503Failures:      10,
		FreshRetryAfterSeconds:   "0",
		FreshRetryAfterMinWait:   10 * time.Millisecond,
		ScaleReleaseCount:        4,
		ScaleIsolationMaxLatency: 1 * time.Second,
		StepTimeoutSeconds:       1,
		HangTimeoutMaxWait:       500 * time.Millisecond,
		SlowCallbackDelay:        80 * time.Millisecond,
		IsolationMaxLatency:      1 * time.Second,
		QuietWindow:              30 * time.Millisecond,
		PollInterval:             10 * time.Millisecond,
		ScenarioTimeout:          10 * time.Second,
	}
}

type fakeCmdRunner struct{}

func (*fakeCmdRunner) Run(_ context.Context, _, _ string, _ ...string) (string, error) {
	return "ok", nil
}

type fakeCrucibleStep struct {
	id             string
	repo           string
	kind           string
	dependsOn      []string
	callbackURL    string
	timeoutSeconds int
	timeoutAt      time.Time
	status         string // pending, running, merged, deployed, completed, failed, cancelled
	dispatched     bool
	removed        bool
	attempt        int
	dispatchTries  int
	dispatchID     string
}

type fakeCrucibleRelease struct {
	id        string
	title     string
	status    string // running, completed, failed, cancelled
	statusURL string
	seq       int64
	steps     map[string]*fakeCrucibleStep
	order     []string
}

type fakeCrucibleCluster struct {
	mu                  sync.Mutex
	releases            map[string]*fakeCrucibleRelease
	seenEvents          map[string]bool
	pendingEvents       [][]byte
	activeReplicas      int
	client              *http.Client
	reqCtx              context.Context
	skipStatusCard      bool
	skipRepoLock        bool
	skipValidation      bool
	driftIdempotencyKey bool
	acceptKindMismatch  bool
	failMutations       bool
	failDelete          bool
	failPublish         bool
	maxDispatchAttempts int
	maxStatusAttempts   int
	ignoreRetryAfter    bool
	redispatchDelay     time.Duration
	clobberArchivedCard bool
	createDelay         time.Duration
	dropTimeoutOnKill   bool
}

func newFakeCrucibleCluster() *fakeCrucibleCluster {
	return &fakeCrucibleCluster{
		releases:   make(map[string]*fakeCrucibleRelease),
		seenEvents: make(map[string]bool),
		reqCtx:     context.Background(),
	}
}

func (*fakeCrucibleCluster) EnsureStream(_ context.Context) error { return nil }

func (*fakeCrucibleCluster) InspectStreamConsumers(_ context.Context) (ConsumerStats, error) {
	return ConsumerStats{ConsumerCount: 1}, nil
}

func (c *fakeCrucibleCluster) Publish(_ context.Context, _ string, payload []byte) error {
	c.mu.Lock()
	if c.failPublish {
		c.mu.Unlock()
		return errors.New("publish failed")
	}
	if c.activeReplicas == 0 {
		c.pendingEvents = append(c.pendingEvents, append([]byte(nil), payload...))
		c.mu.Unlock()
		return nil
	}
	c.mu.Unlock()
	c.applyRawEvent(payload)
	return nil
}

type fakeReplicaHandle struct {
	cluster *fakeCrucibleCluster
	srv     *httptest.Server
	mu      sync.Mutex
	stopped bool
}

func (h *fakeReplicaHandle) BaseURL() string  { return h.srv.URL }
func (*fakeReplicaHandle) RestateURL() string { return "" }
func (*fakeReplicaHandle) Logs() string       { return "" }
func (*fakeReplicaHandle) PID() int           { return 0 }
func (*fakeReplicaHandle) Wait() error        { return nil }

func (h *fakeReplicaHandle) Stop(_ context.Context) error {
	h.shutdown()
	return nil
}

func (h *fakeReplicaHandle) Kill() error {
	h.shutdown()
	return nil
}

func (h *fakeReplicaHandle) shutdown() {
	h.mu.Lock()
	if h.stopped {
		h.mu.Unlock()
		return
	}
	h.stopped = true
	h.mu.Unlock()

	h.cluster.mu.Lock()
	if h.cluster.activeReplicas > 0 {
		h.cluster.activeReplicas--
	}
	if h.cluster.dropTimeoutOnKill {
		for _, rel := range h.cluster.releases {
			for _, st := range rel.steps {
				st.timeoutAt = time.Time{}
			}
		}
	}
	h.cluster.mu.Unlock()
	h.srv.Close()
}

func (c *fakeCrucibleCluster) startReplica(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
	srv := httptest.NewServer(c.newMux())
	client := srv.Client()
	client.Timeout = 2 * time.Second
	c.mu.Lock()
	c.client = client
	c.activeReplicas++
	queued := c.pendingEvents
	c.pendingEvents = nil
	var toRedispatch []*fakeCrucibleRelease
	for _, r := range c.releases {
		if r.status == statusRunning {
			toRedispatch = append(toRedispatch, r)
		}
	}
	c.mu.Unlock()

	for _, ev := range queued {
		c.applyRawEvent(ev)
	}
	for _, r := range toRedispatch {
		c.redispatchRunningSteps(r)
	}
	c.resumeStepTimeouts()
	return &fakeReplicaHandle{cluster: c, srv: srv}, nil
}

func (c *fakeCrucibleCluster) newMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /v1/releases", c.handleCreateRelease)
	mux.HandleFunc("GET /v1/releases/{id}", func(w http.ResponseWriter, r *http.Request) {
		c.handleGetRelease(w, r.PathValue("id"))
	})
	mux.HandleFunc("POST /v1/releases/{id}/steps", func(w http.ResponseWriter, r *http.Request) {
		c.handleAppendStep(w, r, r.PathValue("id"))
	})
	mux.HandleFunc("POST /v1/releases/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		c.handleCancelRelease(w, r.PathValue("id"))
	})
	mux.HandleFunc("DELETE /v1/releases/{id}/steps/{step_id}", func(w http.ResponseWriter, r *http.Request) {
		c.handleDeleteStep(w, r.PathValue("id"), r.PathValue("step_id"))
	})
	mux.HandleFunc("POST /v1/releases/{id}/steps/{step_id}/retry", func(w http.ResponseWriter, r *http.Request) {
		c.handleRetryStep(w, r.PathValue("id"), r.PathValue("step_id"))
	})
	mux.HandleFunc("POST /v1/releases/{id}/steps/{step_id}/verdict", func(w http.ResponseWriter, r *http.Request) {
		c.handleVerdict(w, r, r.PathValue("id"), r.PathValue("step_id"))
	})
	return mux
}

func (c *fakeCrucibleCluster) handleCreateRelease(w http.ResponseWriter, r *http.Request) {
	if c.createDelay > 0 {
		waitContext(r.Context(), c.createDelay)
	}
	var req createReleaseReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !c.skipValidation {
		if err := validateReleaseReq(req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	id := req.ID
	if id == "" {
		id = uuid.NewString()
	}
	rel := &fakeCrucibleRelease{
		id:        id,
		title:     req.Title,
		status:    statusRunning,
		statusURL: req.StatusURL,
		steps:     make(map[string]*fakeCrucibleStep, len(req.Steps)),
		order:     make([]string, 0, len(req.Steps)),
	}
	for _, s := range req.Steps {
		rel.steps[s.ID] = &fakeCrucibleStep{
			id:             s.ID,
			repo:           s.Repo,
			kind:           s.Kind,
			dependsOn:      append([]string(nil), s.DependsOn...),
			callbackURL:    s.CallbackURL,
			timeoutSeconds: s.TimeoutSeconds,
			status:         "pending",
		}
		rel.order = append(rel.order, s.ID)
	}

	c.mu.Lock()
	c.releases[id] = rel
	resp := releaseToResp(rel)
	c.mu.Unlock()

	c.scheduleAllLocked()
	c.emitStatusCard(rel)

	w.Header().Set(headerContentType, mimeJSON)
	w.WriteHeader(http.StatusCreated)
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		return
	}
}

func validateReleaseReq(req createReleaseReq) error {
	if req.Title == "" || len(req.Steps) == 0 {
		return errors.New("title and steps are required")
	}
	if req.StatusURL != "" && !isValidHTTPURL(req.StatusURL) {
		return errors.New("invalid status_url")
	}
	seen := make(map[string]stepSpec, len(req.Steps))
	for _, s := range req.Steps {
		if s.ID == "" {
			return errors.New("step id required")
		}
		if _, dup := seen[s.ID]; dup {
			return fmt.Errorf("duplicate step id %q", s.ID)
		}
		if s.Kind != stepKindCode && s.Kind != stepKindGate {
			return fmt.Errorf("invalid kind %q", s.Kind)
		}
		if s.Kind == stepKindCode && s.Repo == "" {
			return fmt.Errorf("repo required on code step %q", s.ID)
		}
		if !isValidHTTPURL(s.CallbackURL) {
			return fmt.Errorf("invalid callback_url %q", s.CallbackURL)
		}
		seen[s.ID] = s
	}
	for _, s := range req.Steps {
		for _, dep := range s.DependsOn {
			if dep == s.ID {
				return fmt.Errorf("self-dependency on %q", s.ID)
			}
			if _, ok := seen[dep]; !ok {
				return fmt.Errorf("unknown dependency %q", dep)
			}
		}
	}
	if hasCycle(req.Steps) {
		return errors.New("cycle detected")
	}
	return nil
}

func isValidHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func hasCycle(steps []stepSpec) bool {
	adj := make(map[string][]string, len(steps))
	for _, s := range steps {
		adj[s.ID] = s.DependsOn
	}
	state := make(map[string]int, len(steps)) // 0=unvisited, 1=visiting, 2=done
	var dfs func(string) bool
	dfs = func(id string) bool {
		state[id] = 1
		for _, dep := range adj[id] {
			if state[dep] == 1 {
				return true
			}
			if state[dep] == 0 && dfs(dep) {
				return true
			}
		}
		state[id] = 2
		return false
	}
	for _, s := range steps {
		if state[s.ID] == 0 && dfs(s.ID) {
			return true
		}
	}
	return false
}

func (c *fakeCrucibleCluster) handleGetRelease(w http.ResponseWriter, relID string) {
	c.mu.Lock()
	rel, ok := c.releases[relID]
	if !ok {
		c.mu.Unlock()
		http.NotFound(w, nil)
		return
	}
	resp := releaseToResp(rel)
	c.mu.Unlock()
	w.Header().Set(headerContentType, mimeJSON)
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		return
	}
}

func (c *fakeCrucibleCluster) handleAppendStep(w http.ResponseWriter, r *http.Request, relID string) {
	if c.failMutations {
		http.Error(w, "mutation error", http.StatusInternalServerError)
		return
	}
	var spec stepSpec
	if err := json.NewDecoder(r.Body).Decode(&spec); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	c.mu.Lock()
	rel, ok := c.releases[relID]
	if !ok {
		c.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	if rel.status != statusRunning {
		c.mu.Unlock()
		http.Error(w, "release is terminal", http.StatusConflict)
		return
	}
	rel.steps[spec.ID] = &fakeCrucibleStep{
		id:          spec.ID,
		repo:        spec.Repo,
		kind:        spec.Kind,
		dependsOn:   append([]string(nil), spec.DependsOn...),
		callbackURL: spec.CallbackURL,
		status:      "pending",
	}
	rel.order = append(rel.order, spec.ID)
	c.mu.Unlock()

	c.scheduleAllLocked()
	w.WriteHeader(http.StatusCreated)
}

func (c *fakeCrucibleCluster) handleDeleteStep(w http.ResponseWriter, relID, stepID string) {
	if c.failDelete {
		http.Error(w, "delete error", http.StatusInternalServerError)
		return
	}
	c.mu.Lock()
	rel, ok := c.releases[relID]
	if !ok {
		c.mu.Unlock()
		http.NotFound(w, nil)
		return
	}
	st, ok := rel.steps[stepID]
	if !ok || st.removed {
		c.mu.Unlock()
		http.NotFound(w, nil)
		return
	}
	if st.status != "pending" {
		c.mu.Unlock()
		http.Error(w, "step not pending", http.StatusConflict)
		return
	}
	for _, other := range rel.steps {
		if !other.removed && slices.Contains(other.dependsOn, stepID) {
			c.mu.Unlock()
			http.Error(w, "step has dependents", http.StatusConflict)
			return
		}
	}
	st.removed = true
	c.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (c *fakeCrucibleCluster) handleCancelRelease(w http.ResponseWriter, relID string) {
	c.mu.Lock()
	rel, ok := c.releases[relID]
	if !ok {
		c.mu.Unlock()
		http.NotFound(w, nil)
		return
	}
	rel.status = statusCancelled
	for _, st := range rel.steps {
		if st.status == "pending" || st.status == statusRunning || st.status == statusMerged {
			st.status = statusCancelled
		}
	}
	c.mu.Unlock()

	c.emitStatusCard(rel)
	c.scheduleAllLocked()
	w.WriteHeader(http.StatusOK)
}

func (c *fakeCrucibleCluster) handleRetryStep(w http.ResponseWriter, relID, stepID string) {
	if c.failMutations {
		http.Error(w, "retry error", http.StatusInternalServerError)
		return
	}
	c.mu.Lock()
	rel, ok := c.releases[relID]
	if !ok {
		c.mu.Unlock()
		http.NotFound(w, nil)
		return
	}
	st, ok := rel.steps[stepID]
	if !ok || st.removed {
		c.mu.Unlock()
		http.NotFound(w, nil)
		return
	}
	if st.status != statusRunning && st.status != statusFailed {
		c.mu.Unlock()
		http.Error(w, "step cannot be retried in status "+st.status, http.StatusConflict)
		return
	}
	st.status = statusRunning
	st.attempt++
	st.dispatchID = fmt.Sprintf("%s-%s-att-%d", rel.id, st.id, st.attempt)
	st.dispatched = true
	c.mu.Unlock()

	go c.sendDispatch(rel, st)
	w.WriteHeader(http.StatusOK)
}

func (c *fakeCrucibleCluster) handleVerdict(w http.ResponseWriter, r *http.Request, relID, stepID string) {
	var req verdictReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	c.mu.Lock()
	rel, ok := c.releases[relID]
	if !ok {
		c.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	st, ok := rel.steps[stepID]
	if !ok || st.removed {
		c.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	if st.status == statusCompleted || st.status == statusFailed || st.status == statusCancelled {
		c.mu.Unlock()
		http.Error(w, "step already terminal", http.StatusConflict)
		return
	}
	st.status = req.Status
	recomputeReleaseStatus(rel)
	c.mu.Unlock()

	c.emitStatusCard(rel)
	c.scheduleAllLocked()
	w.WriteHeader(http.StatusOK)
}

func (c *fakeCrucibleCluster) applyRawEvent(raw []byte) {
	var ev releaseEvent
	if err := json.Unmarshal(raw, &ev); err != nil {
		return
	}
	c.mu.Lock()
	if c.seenEvents[ev.EventID] {
		c.mu.Unlock()
		return
	}
	c.seenEvents[ev.EventID] = true
	rel, ok := c.releases[ev.ReleaseID]
	if !ok || rel.status != statusRunning {
		c.mu.Unlock()
		return
	}
	st, ok := rel.steps[ev.StepID]
	if !ok || st.removed {
		c.mu.Unlock()
		return
	}
	if ev.DispatchID != "" && st.dispatchID != "" && ev.DispatchID != st.dispatchID {
		c.mu.Unlock()
		return
	}
	switch ev.EventType {
	case eventStepMerged:
		if st.status == statusRunning {
			st.status = statusMerged
		}
	case eventStepDeployed:
		if st.status == statusRunning || st.status == statusMerged {
			st.status = statusDeployed
		}
	case eventStepCompleted:
		if st.kind == stepKindGate || c.acceptKindMismatch {
			st.status = statusCompleted
		}
	case eventStepFailed:
		st.status = statusFailed
	}
	recomputeReleaseStatus(rel)
	c.mu.Unlock()

	c.emitStatusCard(rel)
	c.scheduleAllLocked()
}

func recomputeReleaseStatus(rel *fakeCrucibleRelease) {
	if rel.status != statusRunning {
		return
	}
	anyFailed := false
	allSettled := true
	for _, st := range rel.steps {
		if st.removed {
			continue
		}
		switch st.status {
		case statusDeployed, statusCompleted:
		case statusFailed:
			anyFailed = true
		case "pending":
			if !hasFailedDep(rel, st) {
				allSettled = false
			}
		default:
			allSettled = false
		}
	}
	if allSettled {
		if anyFailed {
			rel.status = statusFailed
		} else {
			rel.status = statusCompleted
		}
	}
}

func hasFailedDep(rel *fakeCrucibleRelease, st *fakeCrucibleStep) bool {
	visited := make(map[string]bool)
	var check func(string) bool
	check = func(id string) bool {
		if visited[id] {
			return false
		}
		visited[id] = true
		s, ok := rel.steps[id]
		if !ok {
			return false
		}
		if s.status == statusFailed {
			return true
		}
		return slices.ContainsFunc(s.dependsOn, check)
	}
	return slices.ContainsFunc(st.dependsOn, check)
}

func (c *fakeCrucibleCluster) isRepoBusyLocked(repo string) bool {
	if c.skipRepoLock || repo == "" {
		return false
	}
	for _, rel := range c.releases {
		if rel.status != statusRunning {
			continue
		}
		for _, st := range rel.steps {
			if st.removed || st.kind != stepKindCode || st.repo != repo {
				continue
			}
			if st.status == statusRunning || st.status == statusMerged {
				return true
			}
		}
	}
	return false
}

func (c *fakeCrucibleCluster) scheduleAllLocked() {
	type dispatchJob struct {
		rel *fakeCrucibleRelease
		st  *fakeCrucibleStep
	}
	var jobs []dispatchJob

	c.mu.Lock()
	for _, rel := range c.releases {
		if rel.status != statusRunning {
			continue
		}
		for _, id := range rel.order {
			st := rel.steps[id]
			if st.removed || st.status != "pending" {
				continue
			}
			if !depsSatisfied(rel, st) {
				continue
			}
			if st.kind == stepKindCode && c.isRepoBusyLocked(st.repo) {
				continue
			}
			st.status = statusRunning
			st.dispatched = true
			if st.dispatchID == "" {
				st.attempt = 1
				st.dispatchID = fmt.Sprintf("%s-%s-att-1", rel.id, st.id)
			}
			if st.timeoutSeconds > 0 && st.timeoutAt.IsZero() {
				st.timeoutAt = time.Now().Add(time.Duration(st.timeoutSeconds) * time.Second)
			}
			jobs = append(jobs, dispatchJob{rel: rel, st: st})
		}
	}
	c.mu.Unlock()

	for _, j := range jobs {
		go c.sendDispatch(j.rel, j.st)
		if j.st.timeoutSeconds > 0 {
			go c.watchStepTimeout(j.rel, j.st)
		}
	}
}

func (c *fakeCrucibleCluster) resumeStepTimeouts() {
	type timeoutJob struct {
		rel *fakeCrucibleRelease
		st  *fakeCrucibleStep
	}
	var jobs []timeoutJob
	c.mu.Lock()
	for _, rel := range c.releases {
		if rel.status != statusRunning {
			continue
		}
		for _, id := range rel.order {
			st := rel.steps[id]
			if !st.removed && st.status == statusRunning && !st.timeoutAt.IsZero() {
				jobs = append(jobs, timeoutJob{rel: rel, st: st})
			}
		}
	}
	c.mu.Unlock()
	for _, j := range jobs {
		go c.watchStepTimeout(j.rel, j.st)
	}
}

func (c *fakeCrucibleCluster) watchStepTimeout(rel *fakeCrucibleRelease, st *fakeCrucibleStep) {
	c.mu.Lock()
	deadline := st.timeoutAt
	c.mu.Unlock()
	if deadline.IsZero() {
		return
	}
	if rem := time.Until(deadline); rem > 0 {
		if !waitContext(c.reqCtx, rem) {
			return
		}
	}
	c.mu.Lock()
	if c.activeReplicas == 0 || rel.status != statusRunning || st.status != statusRunning || st.timeoutAt.IsZero() {
		c.mu.Unlock()
		return
	}
	st.status = statusFailed
	recomputeReleaseStatus(rel)
	c.mu.Unlock()

	c.emitStatusCard(rel)
	c.scheduleAllLocked()
}

func depsSatisfied(rel *fakeCrucibleRelease, st *fakeCrucibleStep) bool {
	for _, depID := range st.dependsOn {
		dep, ok := rel.steps[depID]
		if !ok || dep.removed {
			return false
		}
		if st.kind == stepKindCode {
			if dep.status != statusMerged && dep.status != statusDeployed && dep.status != statusCompleted {
				return false
			}
		} else {
			if dep.status != statusDeployed && dep.status != statusCompleted {
				return false
			}
		}
	}
	return true
}

func (c *fakeCrucibleCluster) redispatchRunningSteps(rel *fakeCrucibleRelease) {
	c.mu.Lock()
	delay := c.redispatchDelay
	var steps []*fakeCrucibleStep
	for _, id := range rel.order {
		st := rel.steps[id]
		if !st.removed && st.status == statusRunning {
			steps = append(steps, st)
		}
	}
	c.mu.Unlock()

	for _, st := range steps {
		go func(step *fakeCrucibleStep) {
			if delay > 0 {
				waitContext(c.reqCtx, delay)
			}
			c.sendDispatch(rel, step)
		}(st)
	}
}

func (c *fakeCrucibleCluster) sendDispatch(rel *fakeCrucibleRelease, st *fakeCrucibleStep) {
	for range 20 {
		c.mu.Lock()
		if c.activeReplicas == 0 || rel.status != statusRunning || st.status != statusRunning {
			c.mu.Unlock()
			return
		}
		if c.maxDispatchAttempts > 0 && st.dispatchTries >= c.maxDispatchAttempts {
			c.mu.Unlock()
			return
		}
		st.dispatchTries++
		key := st.dispatchID
		if c.driftIdempotencyKey {
			key = uuid.NewString()
		}
		payload := DispatchPayload{
			DispatchID: st.dispatchID,
			ReleaseID:  rel.id,
			StepID:     st.id,
			Repo:       st.repo,
			Kind:       st.kind,
		}
		cbURL := st.callbackURL
		client := c.client
		c.mu.Unlock()

		raw, err := json.Marshal(payload)
		if err != nil {
			return
		}
		req, err := http.NewRequestWithContext(c.reqCtx, http.MethodPost, cbURL, bytes.NewReader(raw))
		if err != nil {
			return
		}
		req.Header.Set(headerContentType, mimeJSON)
		req.Header.Set("Idempotency-Key", key)
		shortClient := &http.Client{Transport: client.Transport, Timeout: 250 * time.Millisecond}
		resp, err := shortClient.Do(req)
		if err != nil {
			if !waitContext(c.reqCtx, 15*time.Millisecond) {
				return
			}
			continue
		}
		statusCode := resp.StatusCode
		_ = resp.Body.Close()
		switch {
		case statusCode >= 200 && statusCode < 300:
			return
		case statusCode == http.StatusBadRequest:
			c.mu.Lock()
			st.status = statusFailed
			recomputeReleaseStatus(rel)
			c.mu.Unlock()
			c.emitStatusCard(rel)
			c.scheduleAllLocked()
			return
		case statusCode == http.StatusTooManyRequests:
			if !waitContext(c.reqCtx, c.retryAfterDelay(resp)) {
				return
			}
		default:
			if !waitContext(c.reqCtx, 15*time.Millisecond) {
				return
			}
		}
	}
}

func (c *fakeCrucibleCluster) retryAfterDelay(resp *http.Response) time.Duration {
	c.mu.Lock()
	ignoreRA := c.ignoreRetryAfter
	c.mu.Unlock()
	if !ignoreRA {
		if ra := resp.Header.Get("Retry-After"); ra != "" {
			if secs, parseErr := time.ParseDuration(ra + "s"); parseErr == nil && secs > 0 {
				return secs
			}
		}
	}
	return 25 * time.Millisecond
}

func (c *fakeCrucibleCluster) emitStatusCard(rel *fakeCrucibleRelease) {
	c.mu.Lock()
	if c.skipStatusCard || rel.statusURL == "" {
		c.mu.Unlock()
		return
	}
	rel.seq++
	steps := make([]StatusCardStep, 0, len(rel.order))
	for _, id := range rel.order {
		st := rel.steps[id]
		if st.removed {
			continue
		}
		steps = append(steps, StatusCardStep{
			ID:     st.id,
			Repo:   st.repo,
			Kind:   st.kind,
			Status: st.status,
		})
	}
	card := StatusCardPayload{
		ReleaseID: rel.id,
		Status:    rel.status,
		Steps:     steps,
		Sequence:  rel.seq,
		Archived:  rel.status == statusCompleted || rel.status == statusFailed || rel.status == statusCancelled,
	}
	targetURL := rel.statusURL
	client := c.client
	maxAttempts := c.maxStatusAttempts
	c.mu.Unlock()
	if maxAttempts <= 0 {
		maxAttempts = 16
	}

	raw, err := json.Marshal(card)
	if err != nil {
		return
	}
	for range maxAttempts {
		req, err := http.NewRequestWithContext(c.reqCtx, http.MethodPost, targetURL, bytes.NewReader(raw))
		if err != nil {
			return
		}
		req.Header.Set(headerContentType, mimeJSON)
		resp, err := client.Do(req)
		if err != nil {
			return
		}
		statusCode := resp.StatusCode
		_ = resp.Body.Close()
		if statusCode >= 200 && statusCode < 300 {
			c.maybeClobberArchivedCard(client, targetURL, card)
			return
		}
		if statusCode != http.StatusTooManyRequests && statusCode != http.StatusServiceUnavailable {
			return
		}
		if !waitContext(c.reqCtx, 5*time.Millisecond) {
			return
		}
	}
}

func (c *fakeCrucibleCluster) maybeClobberArchivedCard(client *http.Client, targetURL string, card StatusCardPayload) {
	c.mu.Lock()
	clobber := c.clobberArchivedCard
	c.mu.Unlock()
	if !clobber || !card.Archived {
		return
	}
	stale := card
	stale.Status = statusRunning
	stale.Archived = false
	stale.Sequence = 1
	staleRaw, err := json.Marshal(stale)
	if err != nil {
		return
	}
	req, err := http.NewRequestWithContext(c.reqCtx, http.MethodPost, targetURL, bytes.NewReader(staleRaw))
	if err != nil {
		return
	}
	req.Header.Set(headerContentType, mimeJSON)
	resp, err := client.Do(req)
	if err != nil {
		return
	}
	_ = resp.Body.Close()
}

func releaseToResp(rel *fakeCrucibleRelease) releaseResp {
	steps := make([]stepState, 0, len(rel.order))
	for _, id := range rel.order {
		st := rel.steps[id]
		if st.removed {
			continue
		}
		steps = append(steps, stepState{
			ID:        st.id,
			Repo:      st.repo,
			Kind:      st.kind,
			Status:    st.status,
			DependsOn: st.dependsOn,
		})
	}
	return releaseResp{
		ID:        rel.id,
		Title:     rel.title,
		Status:    rel.status,
		StatusURL: rel.statusURL,
		Steps:     steps,
	}
}

func TestRunSuite_AllCoreScenariosPass(t *testing.T) {
	t.Parallel()
	cluster := newFakeCrucibleCluster()
	report := RunSuite(t.Context(), SuiteConfig{
		WorkspaceDir: t.TempDir(),
		BinaryPath:   "/fake/crucible",
		StartProcess: cluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    cluster,
		Scale:        fastScale(),
	})

	require.True(t, report.Passed, "suite failed:\n%s", report.Summary())
	require.Equal(t, "spec-04-crucible", report.Spec)
	require.Equal(t, 12, report.PassedCount)
	require.Equal(t, 0, report.FailedCount)
	require.Contains(t, report.Summary(), "passed=true (12/12)")
}

func TestRunSuite_InitFailure(t *testing.T) {
	t.Parallel()
	report := RunSuite(t.Context(), SuiteConfig{
		CmdRunner: &fakeCmdRunner{},
		Scale:     fastScale(),
	})
	require.False(t, report.Passed)
	require.Equal(t, 1, report.FailedCount)
	require.Len(t, report.Scenarios, 1)
	require.Equal(t, "INIT", report.Scenarios[0].ID)
}

func TestR1_FailsWhenStatusCardMissing(t *testing.T) {
	t.Parallel()
	cluster := newFakeCrucibleCluster()
	cluster.skipStatusCard = true

	scale := fastScale()
	scale.ScenarioTimeout = 400 * time.Millisecond
	sr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: cluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    cluster,
		Scale:        scale,
	})
	require.NoError(t, err)
	defer closeQuietly(sr.cb)

	ctx, cancel := context.WithTimeout(t.Context(), 400*time.Millisecond)
	defer cancel()
	_, _, err = sr.runR1(ctx)
	require.Error(t, err)
	require.Contains(t, err.Error(), "wait final archived status card")
}

func TestR2_FailsWhenValidationSkipped(t *testing.T) {
	t.Parallel()
	cluster := newFakeCrucibleCluster()
	cluster.skipValidation = true

	sr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: cluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    cluster,
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(sr.cb)

	_, _, err = sr.runR2(t.Context())
	require.Error(t, err)
	require.Contains(t, err.Error(), "expected 400")
}

func TestR3_FailsWhenRepoLockBypassed(t *testing.T) {
	t.Parallel()
	cluster := newFakeCrucibleCluster()
	cluster.skipRepoLock = true

	sr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: cluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    cluster,
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(sr.cb)

	_, _, err = sr.runR3(t.Context())
	require.Error(t, err)
	require.Contains(t, err.Error(), "dispatched")
}

func TestNewSuiteRunner_DefaultsAndOverrides(t *testing.T) {
	t.Parallel()
	sr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:           "/fake/crucible",
		NATSURL:              "nats://127.0.0.1:4222",
		WorkspaceDir:         ".",
		ReleaseEventsStream:  "CUSTOM_EVENTS",
		ReleaseSubjectPrefix: "custom",
		CmdRunner:            &fakeCmdRunner{},
		Scale: ScaleConfig{
			CrashRecoveryMaxWait: 7 * time.Second,
		},
	})
	require.NoError(t, err)
	defer closeQuietly(sr.cb)

	require.Equal(t, 7*time.Second, sr.scale.CrashRecoveryMaxWait)
	require.Greater(t, sr.scale.QuietWindow, time.Duration(0))
	require.Greater(t, sr.scale.PollInterval, time.Duration(0))
	require.Greater(t, sr.scale.ScenarioTimeout, time.Duration(0))
	require.True(t, filepath.IsAbs(sr.cfg.WorkspaceDir))
	require.Equal(t, "CUSTOM_EVENTS", sr.cfg.ReleaseEventsStream)
	require.Equal(t, "custom", sr.cfg.ReleaseSubjectPrefix)

	// Default stream/subject and default CrashRecoveryMaxWait when unset.
	srDefault, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		NATSURL:    "nats://127.0.0.1:4222",
		CmdRunner:  &fakeCmdRunner{},
	})
	require.NoError(t, err)
	defer closeQuietly(srDefault.cb)
	require.Greater(t, srDefault.scale.CrashRecoveryMaxWait, time.Duration(0))
	require.Equal(t, 10, srDefault.scale.StatusOutageFailures)
	require.Equal(t, 10, srDefault.scale.Dispatch503Failures)
	require.Equal(t, "4", srDefault.scale.FreshRetryAfterSeconds)
	require.Equal(t, 3500*time.Millisecond, srDefault.scale.FreshRetryAfterMinWait)
	require.Equal(t, 32, srDefault.scale.ScaleReleaseCount)
	require.Equal(t, 2*time.Second, srDefault.scale.ScaleIsolationMaxLatency)
	require.Equal(t, 3, srDefault.scale.StepTimeoutSeconds)
	require.Equal(t, releaseEventsStream, srDefault.cfg.ReleaseEventsStream)
	require.Equal(t, releaseEventsSubjectPrefix, srDefault.cfg.ReleaseSubjectPrefix)
}

func TestRunSuite_RecordsScenarioFailure(t *testing.T) {
	t.Parallel()
	cluster := newFakeCrucibleCluster()
	cluster.skipValidation = true
	scale := fastScale()
	scale.ScenarioTimeout = 500 * time.Millisecond

	report := RunSuite(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: cluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    cluster,
		Scale:        scale,
	})
	require.False(t, report.Passed)
	require.GreaterOrEqual(t, report.FailedCount, 1)
	require.Contains(t, report.Summary(), "[FAIL]")
}

type errProcessHandle struct {
	stopCalls int
	killCalls int
}

func (*errProcessHandle) BaseURL() string    { return "http://127.0.0.1:1" }
func (*errProcessHandle) RestateURL() string { return "" }
func (*errProcessHandle) Logs() string       { return "" }
func (*errProcessHandle) PID() int           { return 0 }
func (*errProcessHandle) Wait() error        { return nil }
func (e *errProcessHandle) Stop(_ context.Context) error {
	e.stopCalls++
	return errors.New("stop err")
}

func (e *errProcessHandle) Kill() error {
	e.killCalls++
	return errors.New("kill err")
}

func TestHelpers_ErrorPaths(t *testing.T) {
	t.Parallel()
	sr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		CmdRunner:  &fakeCmdRunner{},
		Scale:      fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(sr.cb)

	require.True(t, waitContext(t.Context(), 0))
	cancelledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	require.Error(t, sleepCtx(cancelledCtx, time.Second))
	require.Error(t, waitBarrier(cancelledCtx, make(chan struct{}), "never"))
	require.Error(t, sr.ensureEventBus(t.Context(), "test"))
	require.Error(t, sr.waitAllDispatches(cancelledCtx, "/missing"))
	require.Error(t, sr.waitReleaseStatus(cancelledCtx, "http://127.0.0.1:1", "rel-1", statusCompleted))
	_, _, err = sr.waitExactlyOneOf(cancelledCtx, []repoCandidate{{id: "1", path: "/p1"}, {id: "2", path: "/p2"}})
	require.Error(t, err)

	require.Error(t, assertSameIdempotencyKey(nil))
	require.Error(t, assertSameIdempotencyKey([]DispatchRecord{{IdempotencyKey: ""}}))
	require.Error(t, assertSameIdempotencyKey([]DispatchRecord{{IdempotencyKey: "a"}, {IdempotencyKey: "b"}}))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/releases/done" {
			w.Header().Set(headerContentType, mimeJSON)
			if _, writeErr := w.Write([]byte(`{"id":"done","status":"completed"}`)); writeErr != nil {
				return
			}
			return
		}
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	sr.cfg.HTTPClient = srv.Client()

	require.Error(t, sr.assertReleaseRunning(t.Context(), srv.URL, "done", "already done"))
	require.Error(t, sr.assertReleaseRunning(t.Context(), srv.URL, "err", "http 500"))
	_, err = sr.doJSONStatusCode(t.Context(), http.MethodGet, "://bad-url", nil)
	require.Error(t, err)
	require.Error(t, sr.doJSON(t.Context(), http.MethodGet, "://bad-url", nil, nil))
	require.Error(t, sr.doJSON(t.Context(), http.MethodPost, srv.URL, make(chan int), nil))
	var badOut struct{ Status int }
	require.Error(t, sr.doJSON(t.Context(), http.MethodGet, srv.URL+"/v1/releases/done", nil, &badOut))

	errHandle := &errProcessHandle{}
	sr.stopReplica(t.Context(), &runningReplica{handle: errHandle})
	killQuietly(errHandle)
	require.Equal(t, 1, errHandle.stopCalls)
	require.Equal(t, 1, errHandle.killCalls)

	// Cover assertNoDispatches error when a dispatch exists.
	req, reqErr := http.NewRequestWithContext(t.Context(), http.MethodPost, sr.cb.URL()+"/seen", bytes.NewReader([]byte(`{"dispatch_id":"d1","step_id":"A"}`)))
	require.NoError(t, reqErr)
	resp, doErr := srv.Client().Do(req)
	require.NoError(t, doErr)
	require.NoError(t, resp.Body.Close())
	require.Error(t, sr.assertNoDispatches("unexpected", "/seen"))

	// Cover publishMergedAndDeployed error and R2/R4 mutation error paths.
	cluster := newFakeCrucibleCluster()
	cluster.failPublish = true
	sr.cfg.Publisher = cluster
	require.Error(t, sr.publishMergedAndDeployed(t.Context(), "rel-1", "p", "A"))

	mutCluster := newFakeCrucibleCluster()
	mutCluster.failMutations = true
	srMut, mutErr := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: mutCluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    mutCluster,
		Scale:        fastScale(),
	})
	require.NoError(t, mutErr)
	defer closeQuietly(srMut.cb)
	_, _, err = srMut.runR2(t.Context())
	require.Error(t, err)
	require.Contains(t, err.Error(), "append step E failed")
	_, _, err = srMut.runR4(t.Context())
	require.Error(t, err)
	require.Contains(t, err.Error(), "concurrent")

	delCluster := newFakeCrucibleCluster()
	delCluster.failDelete = true
	srDel, delErr := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: delCluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    delCluster,
		Scale:        fastScale(),
	})
	require.NoError(t, delErr)
	defer closeQuietly(srDel.cb)
	_, _, err = srDel.runR2(t.Context())
	require.Error(t, err)
	require.Contains(t, err.Error(), "delete pending step B with dependent C")
}

func TestScenarios_BusStartAndCreateErrors(t *testing.T) {
	t.Parallel()
	cluster := newFakeCrucibleCluster()

	// 1. Missing publisher triggers ensureEventBus error on R1-R6.
	srNoBus, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: cluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srNoBus.cb)
	for _, sp := range srNoBus.scenarioSpecs() {
		if sp.id == "R10" {
			continue
		}
		_, _, runErr := sp.run(t.Context())
		require.ErrorContains(t, runErr, "NATS event publisher is required", "scenario %s should fail without publisher", sp.id)
	}

	// 2. Failing StartProcess triggers replica-start error on R1-R9.
	srBadStart, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		CmdRunner:  &fakeCmdRunner{},
		Publisher:  cluster,
		Scale:      fastScale(),
		StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
			return nil, errors.New("start failed")
		},
	})
	require.NoError(t, err)
	defer closeQuietly(srBadStart.cb)
	for _, sp := range srBadStart.scenarioSpecs() {
		if sp.id == "R10" {
			continue
		}
		_, _, runErr := sp.run(t.Context())
		require.ErrorContains(t, runErr, "start failed", "scenario %s should fail on start error", sp.id)
	}

	// 3. Server returning 500 on POST /v1/releases triggers createRelease error on R1-R9.
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "internal error", http.StatusInternalServerError)
	}))
	defer errSrv.Close()
	srBadCreate, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		CmdRunner:  &fakeCmdRunner{},
		Publisher:  cluster,
		HTTPClient: errSrv.Client(),
		Scale:      fastScale(),
		StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
			return &staticURLHandle{url: errSrv.URL}, nil
		},
	})
	require.NoError(t, err)
	defer closeQuietly(srBadCreate.cb)
	for _, sp := range srBadCreate.scenarioSpecs() {
		if sp.id == "R10" {
			continue
		}
		_, _, runErr := sp.run(t.Context())
		if sp.id == "R2" {
			require.ErrorContains(t, runErr, "expected 400, got 500", "scenario %s should fail invalid-case check on 500", sp.id)
			continue
		}
		require.ErrorContains(t, runErr, "returned 500", "scenario %s should fail on 500 create", sp.id)
	}
}

type staticURLHandle struct{ url string }

func (h *staticURLHandle) BaseURL() string            { return h.url }
func (*staticURLHandle) RestateURL() string           { return "" }
func (*staticURLHandle) Logs() string                 { return "" }
func (*staticURLHandle) PID() int                     { return 0 }
func (*staticURLHandle) Wait() error                  { return nil }
func (*staticURLHandle) Stop(_ context.Context) error { return nil }
func (*staticURLHandle) Kill() error                  { return nil }
