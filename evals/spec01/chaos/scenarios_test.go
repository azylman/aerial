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
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/stretchr/testify/require"
)

type mockPulseState struct {
	mu          sync.Mutex
	running     bool
	schedules   map[string]*mockSchedule
	runs        map[string][]runRecord
	watches     map[string]*mockWatch
	seenEvents  map[string]bool
	pendingEvts [][]byte
	client      *http.Client
	cancelFns   map[string]context.CancelFunc

	forceStatus       string
	forceNoRuns       bool
	forceBadPayload   bool
	forceDupIdem      bool
	forceRT0016Log    bool
	forceDupWatch     bool
	forceSameIdem     bool
	forceSameEvtID    bool
	forceBadJSON      bool
	forceDupIdemPath  string
	skipPath          string
	skipOnRestart     bool
	restarted         bool
	failEndpoint      string
	failAfterN        int
	endpointCalls     map[string]int
	noDeliveries      bool
	deliveryDelay     time.Duration
	deliveryDelayPath string
}

type mockSchedule struct {
	ID          string
	Type        string
	Status      string
	RunAt       time.Time
	CallbackURL string
	Payload     map[string]any
	Gen         int
}

type mockWatch struct {
	ID          string
	Source      string
	EventType   string
	Mode        string
	CallbackURL string
	Active      bool
}

func newMockPulseState(t *testing.T) *mockPulseState {
	t.Helper()
	return &mockPulseState{
		schedules:     make(map[string]*mockSchedule),
		runs:          make(map[string][]runRecord),
		watches:       make(map[string]*mockWatch),
		seenEvents:    make(map[string]bool),
		client:        newLoopbackTestClient(t, 50*time.Millisecond),
		cancelFns:     make(map[string]context.CancelFunc),
		endpointCalls: make(map[string]int),
	}
}

func (m *mockPulseState) shouldFail(ep string) bool {
	if m.failEndpoint != ep {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.endpointCalls[ep]++
	return m.endpointCalls[ep] > m.failAfterN
}

func (*mockPulseState) EnsureStream(_ context.Context) error { return nil }

func (m *mockPulseState) Publish(ctx context.Context, _ string, payload []byte) error {
	m.mu.Lock()
	running := m.running
	if !running {
		m.pendingEvts = append(m.pendingEvts, append([]byte(nil), payload...))
		m.mu.Unlock()
		return nil
	}
	m.mu.Unlock()
	m.processEvent(ctx, payload)
	return nil
}

func (m *mockPulseState) flushPending(ctx context.Context) {
	m.mu.Lock()
	pending := m.pendingEvts
	m.pendingEvts = nil
	m.mu.Unlock()
	for _, raw := range pending {
		m.processEvent(ctx, raw)
	}
}

func (m *mockPulseState) processEvent(ctx context.Context, raw []byte) {
	var env eventEnvelope
	if err := json.Unmarshal(raw, &env); err != nil || env.EventID == "" {
		return
	}

	m.mu.Lock()
	var targets []*mockWatch
	for _, w := range m.watches {
		if !w.Active || w.Source != env.Source || w.EventType != env.EventType {
			continue
		}
		key := w.ID + ":" + env.EventID
		if m.seenEvents[key] {
			continue
		}
		m.seenEvents[key] = true
		cp := *w
		targets = append(targets, &cp)
		if w.Mode == watchOneShot {
			w.Active = false
		}
	}
	m.mu.Unlock()

	for _, w := range targets {
		m.deliverWatch(ctx, w, env)
		if m.forceDupWatch && w.Mode == watchOneShot {
			dupEnv := env
			dupEnv.EventID += "-dup"
			m.deliverWatch(ctx, w, dupEnv)
		}
	}
}

func (m *mockPulseState) deliverWatch(ctx context.Context, w *mockWatch, env eventEnvelope) {
	if m.skipPath != "" && strings.HasSuffix(w.CallbackURL, m.skipPath) {
		return
	}
	occID := env.EventID
	if m.forceSameEvtID {
		occID = "same-evt"
	}
	body, err := json.Marshal(map[string]any{
		"delivery_id":   uuid.NewString(),
		"trigger_kind":  "watch",
		"trigger_id":    w.ID,
		"occurrence_id": occID,
		"event":         env,
	})
	if err != nil {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.CallbackURL, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "watch:"+w.ID+":"+env.EventID)
	resp, err := m.client.Do(req)
	if err == nil {
		if closeErr := resp.Body.Close(); closeErr != nil {
			return
		}
	}
}

func (m *mockPulseState) scheduleFireDelay(sc *mockSchedule) time.Duration {
	delay := time.Until(sc.RunAt)
	if m.deliveryDelay > 0 && (m.deliveryDelayPath == "" || strings.HasSuffix(sc.CallbackURL, m.deliveryDelayPath)) {
		delay += m.deliveryDelay
	}
	return delay
}

func (m *mockPulseState) fireSchedule(ctx context.Context, id string, gen int) {
	m.mu.Lock()
	sc, ok := m.schedules[id]
	if !ok || sc.Gen != gen || sc.Status != statusActive {
		m.mu.Unlock()
		return
	}
	delay := m.scheduleFireDelay(sc)
	cbURL := sc.CallbackURL
	payload := sc.Payload
	if m.forceBadPayload {
		payload = map[string]any{"v": 99}
	}
	typ := sc.Type
	occ := sc.RunAt.Format(time.RFC3339Nano)
	m.mu.Unlock()

	if delay > 0 && !waitContext(ctx, delay) {
		return
	}

	idemKey := fmt.Sprintf("sched:%s:%d:%s", id, gen, occ)
	for attempt := 1; attempt <= 10; attempt++ {
		if !m.isScheduleRunnable(id, gen) {
			return
		}
		if m.forceDupIdem || (m.forceDupIdemPath != "" && strings.HasSuffix(cbURL, m.forceDupIdemPath)) {
			idemKey = fmt.Sprintf("sched:%s:%d:%d:%s", id, gen, attempt, uuid.NewString())
		}
		if m.forceSameIdem {
			idemKey = "same-key"
		}
		code, retryAfter, err := m.sendCallback(ctx, cbURL, id, occ, idemKey, payload)
		if err != nil {
			if !waitContext(ctx, 5*time.Millisecond) {
				return
			}
			continue
		}
		if m.recordAttempt(id, gen, typ, attempt, code) {
			return
		}
		wait := 5 * time.Millisecond
		if retryAfter != "" {
			wait = 15 * time.Millisecond
		}
		if !waitContext(ctx, wait) {
			return
		}
	}
}

func (m *mockPulseState) isScheduleRunnable(id string, gen int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, exists := m.schedules[id]
	return exists && cur.Gen == gen && cur.Status == statusActive && m.running
}

func (m *mockPulseState) sendCallback(ctx context.Context, cbURL, id, occ, idemKey string, payload map[string]any) (int, string, error) {
	if m.noDeliveries || (m.skipPath != "" && strings.HasSuffix(cbURL, m.skipPath) && (!m.skipOnRestart || m.restarted)) {
		return http.StatusOK, "", nil
	}
	var rawPayload any = payload
	if m.forceBadJSON {
		rawPayload = "not-an-object"
	}
	body, err := json.Marshal(map[string]any{
		"delivery_id":   uuid.NewString(),
		"trigger_kind":  "schedule",
		"trigger_id":    id,
		"occurrence_id": occ,
		"payload":       rawPayload,
	})
	if err != nil {
		return 0, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cbURL, bytes.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", idemKey)
	resp, err := m.client.Do(req)
	if err != nil {
		return 0, "", err
	}
	if closeErr := resp.Body.Close(); closeErr != nil {
		return 0, "", closeErr
	}
	return resp.StatusCode, resp.Header.Get("Retry-After"), nil
}

func (m *mockPulseState) recordAttempt(id string, gen int, typ string, attempt, code int) bool {
	if code >= 200 && code < 300 {
		m.recordSuccess(id, gen, typ, attempt, code)
		return true
	}
	if code < 400 || code >= 500 || code == http.StatusTooManyRequests {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if cur, ok := m.schedules[id]; ok {
		if typ == scheduleRecur {
			cur.RunAt = cur.RunAt.Add(time.Minute)
		}
		if m.forceStatus != "" {
			cur.Status = m.forceStatus
		}
	}
	if !m.forceNoRuns {
		m.runs[id] = append(m.runs[id], runRecord{
			RunID:      uuid.NewString(),
			ScheduleID: id,
			Status:     statusFailed,
			HTTPStatus: code,
			Attempts:   attempt,
		})
	}
	return true
}

func (m *mockPulseState) recordSuccess(id string, gen int, typ string, attempt, code int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.schedules[id]
	if !ok || cur.Gen != gen {
		return
	}
	switch typ {
	case scheduleOneShot:
		cur.Status = statusCompleted
	case scheduleRecur:
		cur.RunAt = cur.RunAt.Add(time.Minute)
	}
	if m.forceStatus != "" {
		cur.Status = m.forceStatus
	}
	if !m.forceNoRuns {
		m.runs[id] = append(m.runs[id], runRecord{
			RunID:      uuid.NewString(),
			ScheduleID: id,
			Status:     statusSucceeded,
			HTTPStatus: code,
			Attempts:   attempt,
		})
	}
}

func (m *mockPulseState) handler(ctx context.Context) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/v1/schedules", func(w http.ResponseWriter, r *http.Request) {
		if m.shouldFail("POST /v1/schedules") {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		m.handleCreateSchedule(ctx, w, r)
	})
	mux.HandleFunc("/v1/schedules/", func(w http.ResponseWriter, r *http.Request) {
		ep := r.Method + " /v1/schedules/*"
		if strings.HasSuffix(r.URL.Path, "/runs") {
			ep = "GET /v1/schedules/*/runs"
		}
		if m.shouldFail(ep) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		m.handleScheduleItem(ctx, w, r)
	})
	mux.HandleFunc("/v1/watches", func(w http.ResponseWriter, r *http.Request) {
		if m.shouldFail("POST /v1/watches") {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		m.handleCreateWatch(w, r)
	})
	return mux
}

func (m *mockPulseState) handleCreateSchedule(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req scheduleReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	id := uuid.NewString()
	runAt := time.Now().UTC().Add(10 * time.Millisecond)
	if req.RunAt != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, req.RunAt); err == nil {
			runAt = parsed
		}
	}
	m.mu.Lock()
	m.schedules[id] = &mockSchedule{
		ID:          id,
		Type:        req.Type,
		Status:      statusActive,
		RunAt:       runAt,
		CallbackURL: req.CallbackURL,
		Payload:     req.Payload,
		Gen:         1,
	}
	scCtx, cancel := context.WithCancel(ctx)
	m.cancelFns[id] = cancel
	m.mu.Unlock()

	go m.fireSchedule(scCtx, id, 1)
	w.WriteHeader(http.StatusCreated)
	if err := json.NewEncoder(w).Encode(scheduleResp{ID: id, Type: req.Type, Status: statusActive, NextRunAt: runAt}); err != nil {
		return
	}
}

func (m *mockPulseState) handleScheduleItem(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/v1/schedules/")
	if id, isRuns := strings.CutSuffix(trimmed, "/runs"); isRuns {
		m.mu.Lock()
		runs := append([]runRecord(nil), m.runs[id]...)
		m.mu.Unlock()
		if err := json.NewEncoder(w).Encode(runs); err != nil {
			return
		}
		return
	}
	id := trimmed
	switch r.Method {
	case http.MethodGet:
		m.mu.Lock()
		sc, ok := m.schedules[id]
		var resp scheduleResp
		if ok {
			resp = scheduleResp{ID: sc.ID, Type: sc.Type, Status: sc.Status, NextRunAt: sc.RunAt}
		}
		m.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := json.NewEncoder(w).Encode(resp); err != nil {
			return
		}
	case http.MethodPatch:
		m.handlePatchSchedule(ctx, w, r, id)
	case http.MethodDelete:
		m.mu.Lock()
		if sc, ok := m.schedules[id]; ok {
			sc.Gen++
			sc.Status = "cancelled"
		}
		if c, has := m.cancelFns[id]; has {
			c()
		}
		m.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}
}

func (m *mockPulseState) handlePatchSchedule(ctx context.Context, w http.ResponseWriter, r *http.Request, id string) {
	var patch map[string]any
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	m.mu.Lock()
	sc, ok := m.schedules[id]
	if !ok {
		m.mu.Unlock()
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if c, has := m.cancelFns[id]; has {
		c()
	}
	sc.Gen++
	if ra, okRa := patch["run_at"].(string); okRa {
		if parsed, err := time.Parse(time.RFC3339Nano, ra); err == nil {
			sc.RunAt = parsed
		}
	}
	if pl, okPl := patch["payload"].(map[string]any); okPl {
		sc.Payload = pl
	}
	scCtx, cancel := context.WithCancel(ctx)
	m.cancelFns[id] = cancel
	gen := sc.Gen
	m.mu.Unlock()
	go m.fireSchedule(scCtx, id, gen)
	if err := json.NewEncoder(w).Encode(scheduleResp{ID: sc.ID, Type: sc.Type, Status: sc.Status, NextRunAt: sc.RunAt}); err != nil {
		return
	}
}

func (m *mockPulseState) handleCreateWatch(w http.ResponseWriter, r *http.Request) {
	var req watchReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	id := uuid.NewString()
	m.mu.Lock()
	m.watches[id] = &mockWatch{
		ID:          id,
		Source:      req.Source,
		EventType:   req.EventType,
		Mode:        req.Mode,
		CallbackURL: req.CallbackURL,
		Active:      true,
	}
	m.mu.Unlock()
	w.WriteHeader(http.StatusCreated)
	if err := json.NewEncoder(w).Encode(watchResp{ID: id, Status: statusActive}); err != nil {
		return
	}
}

type mockProcessController struct {
	state           *mockPulseState
	startErr        error
	failStartOnCall int
	startCalls      int
	startedCfgs     []ReplicaConfig
	onStart         func(ReplicaConfig) error
	mu              sync.Mutex
}

type mockProcessHandle struct {
	state   *mockPulseState
	srv     *http.Server
	cancel  context.CancelFunc
	stopped chan struct{}
}

func (c *mockProcessController) Start(ctx context.Context, cfg ReplicaConfig) (ProcessHandle, error) {
	c.mu.Lock()
	c.startCalls++
	call := c.startCalls
	c.startedCfgs = append(c.startedCfgs, cfg)
	onStart := c.onStart
	c.mu.Unlock()
	if c.startErr != nil || (c.failStartOnCall > 0 && call == c.failStartOnCall) {
		if c.startErr != nil {
			return nil, c.startErr
		}
		return nil, errors.New("start failed on nth call")
	}
	if onStart != nil {
		if err := onStart(cfg); err != nil {
			return nil, err
		}
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", cfg.HTTPPort))
	if err != nil {
		return nil, err
	}
	repCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	srv := &http.Server{
		Handler:           c.state.handler(repCtx),
		ReadHeaderTimeout: 2 * time.Second,
	}
	h := &mockProcessHandle{
		state:   c.state,
		srv:     srv,
		cancel:  cancel,
		stopped: make(chan struct{}),
	}
	c.state.mu.Lock()
	c.state.running = true
	var toRestart []struct {
		id  string
		gen int
	}
	for id, sc := range c.state.schedules {
		if sc.Status == statusActive && sc.Type == scheduleOneShot {
			_, scCancel := context.WithCancel(repCtx)
			c.state.cancelFns[id] = scCancel
			toRestart = append(toRestart, struct {
				id  string
				gen int
			}{id: id, gen: sc.Gen})
		}
	}
	c.state.mu.Unlock()

	for _, item := range toRestart {
		go c.state.fireSchedule(repCtx, item.id, item.gen)
	}
	go c.state.flushPending(repCtx)
	go func() {
		defer close(h.stopped)
		if serveErr := srv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			return
		}
	}()
	return h, nil
}

func (*mockProcessController) WaitHealthy(_ context.Context, _ string) error { return nil }

func (*mockProcessHandle) PID() int { return 42 }

func (h *mockProcessHandle) Kill() error {
	h.state.mu.Lock()
	h.state.running = false
	h.state.restarted = true
	h.state.mu.Unlock()
	h.cancel()
	closeQuietly(h.srv)
	<-h.stopped
	return nil
}

func (h *mockProcessHandle) Stop(ctx context.Context) error {
	h.state.mu.Lock()
	h.state.running = false
	h.state.mu.Unlock()
	h.cancel()
	err := h.srv.Shutdown(ctx)
	<-h.stopped
	return err
}

func (h *mockProcessHandle) Wait() error {
	<-h.stopped
	return nil
}

func (h *mockProcessHandle) Logs() string {
	if h.state.forceRT0016Log {
		return "error RT0016 non-deterministic"
	}
	return ""
}

type mockCmdRunner struct {
	err     error
	listOut string
	listErr error
	calls   *[][]string
}

func (r mockCmdRunner) Run(_ context.Context, _, name string, args ...string) (string, error) {
	if r.calls != nil {
		*r.calls = append(*r.calls, append([]string{name}, args...))
	}
	if len(args) > 0 && args[0] == "list" {
		if r.listOut != "" || r.listErr != nil {
			return r.listOut, r.listErr
		}
		return "main example.com/pulse\n", nil
	}
	return "ok", r.err
}

func fastScale() ScaleConfig {
	return ScaleConfig{
		OneShotDelay:       20 * time.Millisecond,
		DueSkewTolerance:   150 * time.Millisecond,
		PatchOrigDelay:     250 * time.Millisecond,
		PatchEditDelay:     10 * time.Millisecond,
		PatchNewDelay:      450 * time.Millisecond,
		PostKillWait:       2 * time.Millisecond,
		RetryAfterSeconds:  "1",
		RetryAfterMinWait:  10 * time.Millisecond,
		HangTimeoutMaxWait: 2 * time.Second,
		SlowCallbackDelay:  10 * time.Millisecond,
		C6ValidCount:       5,
		C6DupCount:         2,
		C6MalformedCount:   2,
		BurstCount:         8,
		BurstDelay:         2 * time.Millisecond,
		C8ScheduleCount:    4,
		C8WatchCount:       2,
		QuietWindow:        20 * time.Millisecond,
		ScenarioTimeout:    5 * time.Second,
	}
}

func TestRunSuitePass(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	replaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/deployments" {
			if _, wErr := io.WriteString(w, `{"deployments":[{"id":"dep-1"}]}`); wErr != nil {
				return
			}
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(replaySrv.Close)

	state := newMockPulseState(t)
	report := RunSuite(ctx, SuiteConfig{
		WorkspaceDir:            t.TempDir(),
		BinaryPath:              "/mock/pulse",
		RestateReplayAdminURL:   replaySrv.URL,
		RestateReplayIngressURL: replaySrv.URL,
		Controller:              &mockProcessController{state: state},
		HTTPClient:              newLoopbackTestClient(t, 2*time.Second),
		CmdRunner:               mockCmdRunner{},
		Publisher:               state,
		Scale:                   fastScale(),
	})

	require.True(t, report.Passed, report.Summary())
	require.Equal(t, 9, report.PassedCount)
	require.Equal(t, 0, report.FailedCount)
	require.Contains(t, report.Summary(), "Pulse Chaos Suite: passed=true (9/9)")
}

func TestRunSuiteScenarioFailures(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name            string
		forceStatus     string
		forceNoRuns     bool
		forceBadPayload bool
		forceDupIdem    bool
		forceRT0016     bool
		wantFailID      string
	}{
		{name: "c1_wrong_status", forceStatus: "active", wantFailID: "C1"},
		{name: "c1_no_runs", forceNoRuns: true, wantFailID: "C1"},
		{name: "c2_bad_payload", forceBadPayload: true, wantFailID: "C2"},
		{name: "c3_c5_dup_idem_key", forceDupIdem: true, wantFailID: "C5"},
		{name: "c9_rt0016_detected", forceRT0016: true, wantFailID: "C9"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()

			replaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/deployments" {
					if _, wErr := io.WriteString(w, `{"deployments":[{"id":"dep-1"}]}`); wErr != nil {
						return
					}
					return
				}
				w.WriteHeader(http.StatusOK)
			}))
			t.Cleanup(replaySrv.Close)

			state := newMockPulseState(t)
			state.forceStatus = tc.forceStatus
			state.forceNoRuns = tc.forceNoRuns
			state.forceBadPayload = tc.forceBadPayload
			state.forceDupIdem = tc.forceDupIdem
			state.forceRT0016Log = tc.forceRT0016

			report := RunSuite(ctx, SuiteConfig{
				WorkspaceDir:            t.TempDir(),
				BinaryPath:              "/mock/pulse",
				RestateReplayAdminURL:   replaySrv.URL,
				RestateReplayIngressURL: replaySrv.URL,
				Controller:              &mockProcessController{state: state},
				HTTPClient:              newLoopbackTestClient(t, 2*time.Second),
				CmdRunner:               mockCmdRunner{},
				Publisher:               state,
				Scale:                   fastScale(),
			})
			require.False(t, report.Passed)
			var found bool
			for _, sc := range report.Scenarios {
				if sc.ID == tc.wantFailID && !sc.Passed {
					found = true
				}
			}
			require.True(t, found, "expected %s to fail in %s", tc.wantFailID, report.Summary())
		})
	}
}

func TestRunSuiteErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		cfg  SuiteConfig
	}{
		{
			name: "missing_workspace_and_binary",
			cfg:  SuiteConfig{},
		},
		{
			name: "build_failure",
			cfg: SuiteConfig{
				WorkspaceDir: "/tmp/nonexistent",
				CmdRunner:    mockCmdRunner{err: errors.New("compile failed")},
			},
		},
		{
			name: "start_failure_marks_scenarios_failed",
			cfg: SuiteConfig{
				BinaryPath: "/mock/pulse",
				Controller: &mockProcessController{startErr: errors.New("exec failed")},
				CmdRunner:  mockCmdRunner{err: errors.New("race failed")},
				Scale:      ScaleConfig{ScenarioTimeout: time.Second},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rep := RunSuite(t.Context(), tc.cfg)
			require.False(t, rep.Passed)
			require.GreaterOrEqual(t, rep.FailedCount, 1)
		})
	}
}

func TestMain(m *testing.M) {
	if os.Getenv("PULSE_CHAOS_HELPER") == "1" {
		runHelperProcess()
		return
	}
	os.Exit(m.Run())
}

func runHelperProcess() {
	if _, wErr := os.Stdout.WriteString("helper-ready\n"); wErr != nil {
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	<-ctx.Done()
}

func TestOSProcessControllerLifecycle(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	port, err := AllocatePort(ctx)
	require.NoError(t, err)
	require.Positive(t, port)

	ctrl := &OSProcessController{}
	_, err = ctrl.Start(ctx, ReplicaConfig{})
	require.Error(t, err)

	exe, err := os.Executable()
	require.NoError(t, err)

	h1, err := ctrl.Start(ctx, ReplicaConfig{
		BinaryPath:          exe,
		HTTPPort:            port,
		RestatePort:         port + 1,
		DatabaseURL:         "postgres://u:p@h:5432/db",
		NATSURL:             "nats://h:4222",
		RestateIngressURL:   "http://h:8080",
		RestateAdminURL:     "http://h:9070",
		RestateAdvertiseURL: "http://h:9080",
		ExtraEnv:            []string{"PULSE_CHAOS_HELPER=1"},
	})
	require.NoError(t, err)
	require.Positive(t, h1.PID())

	require.NoError(t, h1.Kill())
	require.Error(t, h1.Wait())

	// Test Stop with SIGTERM on helper process.
	h2, err := ctrl.Start(ctx, ReplicaConfig{
		BinaryPath: exe,
		ExtraEnv:   []string{"PULSE_CHAOS_HELPER=1"},
	})
	require.NoError(t, err)
	require.NoError(t, h2.Stop(ctx))
	require.Empty(t, h2.Logs())

	var attempts int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		attempts++
		cur := attempts
		mu.Unlock()
		if cur < 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	ctrl.Client = srv.Client()
	require.NoError(t, ctrl.WaitHealthy(ctx, srv.URL))

	shortCtx, shortCancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer shortCancel()
	require.Error(t, ctrl.WaitHealthy(shortCtx, "http://127.0.0.1:1/healthz"))
}

func TestOSCommandRunnerAndNATSPublisher(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	out, err := (OSCommandRunner{}).Run(ctx, t.TempDir(), "go", "env", "GOVERSION")
	require.NoError(t, err)
	require.Contains(t, out, "go")

	ns, err := natsserver.NewServer(&natsserver.Options{
		Host:      "127.0.0.1",
		Port:      -1,
		JetStream: true,
		StoreDir:  t.TempDir(),
	})
	require.NoError(t, err)
	go ns.Start()
	t.Cleanup(ns.Shutdown)
	require.True(t, ns.ReadyForConnections(3*time.Second))

	pub := &natsEventPublisher{natsURL: ns.ClientURL()}
	require.NoError(t, pub.EnsureStream(ctx))
	require.NoError(t, pub.Publish(ctx, "events.test.ok", []byte(`{"event_id":"1"}`)))

	badPub := &natsEventPublisher{natsURL: "nats://127.0.0.1:1"}
	require.Error(t, badPub.EnsureStream(ctx))
	require.Error(t, badPub.Publish(ctx, "events.test.ok", []byte(`{}`)))

	require.Error(t, assertSameIdempotencyKey(nil))
	require.Error(t, assertSameIdempotencyKey([]Delivery{{IdempotencyKey: ""}}))
	require.Error(t, assertSameIdempotencyKey([]Delivery{{IdempotencyKey: "a"}, {IdempotencyKey: "b"}}))
	require.NoError(t, assertSameIdempotencyKey([]Delivery{{IdempotencyKey: "a"}, {IdempotencyKey: "a"}}))
}

func TestReplayAndDoJSON(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	// Replay server returning empty deployments and 500 error.
	emptyReplay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, wErr := io.WriteString(w, `{"deployments":[]}`); wErr != nil {
			return
		}
	}))
	t.Cleanup(emptyReplay.Close)

	state := newMockPulseState(t)
	sr, err := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath:              "/mock/pulse",
		RestateReplayAdminURL:   emptyReplay.URL,
		RestateReplayIngressURL: emptyReplay.URL,
		Controller:              &mockProcessController{state: state},
		HTTPClient:              newLoopbackTestClient(t, time.Second),
		CmdRunner:               mockCmdRunner{},
		Scale:                   fastScale(),
	})
	require.NoError(t, err)
	t.Cleanup(func() { closeQuietly(sr.cb) })

	msg, _, err := sr.runC9(ctx)
	require.NoError(t, err)
	require.Contains(t, msg, "no Restate deployment registered")

	// Failing HTTP endpoints cover doJSON and scenario error paths.
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		if _, wErr := io.WriteString(w, "boom"); wErr != nil {
			return
		}
	}))
	t.Cleanup(errSrv.Close)

	require.Error(t, sr.doJSON(ctx, http.MethodPost, errSrv.URL+"/v1/schedules", map[string]any{"a": 1}, nil))
	require.Error(t, sr.patchSchedule(ctx, errSrv.URL, "id1", map[string]any{}))
	require.Error(t, sr.deleteSchedule(ctx, errSrv.URL, "id1"))
	_, err = sr.getSchedule(ctx, errSrv.URL, "id1")
	require.Error(t, err)
	_, err = sr.getScheduleRuns(ctx, errSrv.URL, "id1")
	require.Error(t, err)
	require.Error(t, sr.createWatch(ctx, errSrv.URL, watchReq{}))
	_, err = sr.hasRestateDeployment(ctx, errSrv.URL)
	require.Error(t, err)

	shortCtx, shortCancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer shortCancel()
	require.Error(t, sr.waitScheduleCompleted(shortCtx, errSrv.URL, "id1"))
}

func TestRunSuiteStepFailures(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	// Exercise scenario-level HTTP failures across C1-C8 (immediate and after 1st call).
	for _, tc := range []struct {
		ep       string
		after    int
		wantFail string
	}{
		{"POST /v1/schedules", 0, "C1"},
		{"POST /v1/schedules", 1, "C1"},
		{"PATCH /v1/schedules/*", 0, "C2"},
		{"DELETE /v1/schedules/*", 0, "C2"},
		{"GET /v1/schedules/*", 0, "C1"},
		{"GET /v1/schedules/*/runs", 0, "C1"},
		{"GET /v1/schedules/*/runs", 1, "C1"},
		{"POST /v1/watches", 0, "C6"},
		{"POST /v1/watches", 1, "C6"},
	} {
		epState := newMockPulseState(t)
		epState.failEndpoint = tc.ep
		epState.failAfterN = tc.after
		epScale := fastScale()
		epScale.ScenarioTimeout = 500 * time.Millisecond
		rep := RunSuite(ctx, SuiteConfig{
			BinaryPath: "/mock/pulse",
			Controller: &mockProcessController{state: epState},
			HTTPClient: newLoopbackTestClient(t, time.Second),
			CmdRunner:  mockCmdRunner{},
			Publisher:  epState,
			Scale:      epScale,
		})
		require.False(t, rep.Passed)
		var matched ScenarioResult
		for _, sc := range rep.Scenarios {
			if sc.ID == tc.wantFail {
				matched = sc
				break
			}
		}
		require.False(t, matched.Passed, "expected %s to fail for %s (after=%d): %s", tc.wantFail, tc.ep, tc.after, rep.Summary())
		require.Contains(t, matched.Detail, "500", "expected HTTP 500 failure on %s for %s (after=%d)", tc.wantFail, tc.ep, tc.after)
	}

	// C1 & C4 skew out of tolerance.
	skewState := newMockPulseState(t)
	skewState.deliveryDelay = 20 * time.Millisecond
	skewScale := fastScale()
	skewScale.OneShotDelay = 30 * time.Millisecond
	skewScale.DueSkewTolerance = 5 * time.Millisecond
	skewSR, err := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/mock/pulse",
		Controller: &mockProcessController{state: skewState},
		Scale:      skewScale,
	})
	require.NoError(t, err)
	_, _, err = skewSR.runC1(ctx)
	require.ErrorContains(t, err, "due skew")
	_, _, err = skewSR.runC4(ctx)
	require.ErrorContains(t, err, "schedule B skew")
	closeQuietly(skewSR.cb)

	// Exercise WaitForDeliveries timeouts and publisher failures.
	noDelState := newMockPulseState(t)
	noDelState.noDeliveries = true
	noDelScale := fastScale()
	noDelScale.ScenarioTimeout = 40 * time.Millisecond
	noDelRep := RunSuite(ctx, SuiteConfig{
		BinaryPath: "/mock/pulse",
		Controller: &mockProcessController{state: noDelState},
		HTTPClient: newLoopbackTestClient(t, time.Second),
		CmdRunner:  mockCmdRunner{},
		Publisher:  failingPublisher{ensureErr: errors.New("stream down")},
		Scale:      noDelScale,
	})
	require.False(t, noDelRep.Passed)
	require.Contains(t, noDelRep.Summary(), "stream down")

	pubFailState := newMockPulseState(t)
	pubFailRep := RunSuite(ctx, SuiteConfig{
		BinaryPath: "/mock/pulse",
		Controller: &mockProcessController{state: pubFailState},
		HTTPClient: newLoopbackTestClient(t, time.Second),
		CmdRunner:  mockCmdRunner{},
		Publisher:  failingPublisher{publishErr: errors.New("publish down")},
		Scale:      noDelScale,
	})
	require.False(t, pubFailRep.Passed)
	require.Contains(t, pubFailRep.Summary(), "publish down")

	// Test OSProcessController stdout capture and unhealthy WaitHealthy.
	ctrl := &OSProcessController{}
	h, err := ctrl.Start(ctx, ReplicaConfig{BinaryPath: "/bin/echo"})
	require.NoError(t, err)
	require.NoError(t, h.Wait())
	require.Equal(t, "\n", h.Logs())

	unhealthySR, err := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/mock/pulse",
		Controller: failingHealthController{state: newMockPulseState(t)},
		Scale:      fastScale(),
	})
	require.NoError(t, err)
	t.Cleanup(func() { closeQuietly(unhealthySR.cb) })
	_, err = unhealthySR.startReplica(ctx, "", "")
	require.Error(t, err)

	// Nil publisher errors on C6/C7/C8.
	nilPubSR, err := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/mock/pulse",
		Controller: &mockProcessController{state: newMockPulseState(t)},
		Scale:      fastScale(),
	})
	require.NoError(t, err)
	t.Cleanup(func() { closeQuietly(nilPubSR.cb) })
	_, _, err = nilPubSR.runC6(ctx)
	require.Error(t, err)
	_, _, err = nilPubSR.runC7(ctx)
	require.Error(t, err)
	_, _, err = nilPubSR.runC8(ctx)
	require.Error(t, err)

	// C5 429 retry gap too short.
	gapState := newMockPulseState(t)
	gapScale := fastScale()
	gapScale.RetryAfterMinWait = 10 * time.Second
	gapSR, err := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/mock/pulse",
		Controller: &mockProcessController{state: gapState},
		Scale:      gapScale,
	})
	require.NoError(t, err)
	t.Cleanup(func() { closeQuietly(gapSR.cb) })
	_, _, err = gapSR.runC5(ctx)
	require.Error(t, err)
}

func TestProcessNilHandlesAndAssertions(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	// Invalid JSON POST records raw body with empty parsed fields.
	badBodyCB, err := NewCallbackServer(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { closeQuietly(badBodyCB) })
	badReq, err := http.NewRequestWithContext(ctx, http.MethodPost, badBodyCB.URL()+"/bad-json", bytes.NewBufferString("not-json"))
	require.NoError(t, err)
	badResp, err := newLoopbackTestClient(t, time.Second).Do(badReq)
	require.NoError(t, err)
	require.NoError(t, badResp.Body.Close())
	require.Equal(t, http.StatusOK, badResp.StatusCode)
	badDels := badBodyCB.Deliveries("/bad-json")
	require.Len(t, badDels, 1)
	require.Equal(t, []byte("not-json"), badDels[0].RawBody)
	require.Empty(t, badDels[0].Payload)
	require.Empty(t, badDels[0].DeliveryID)
	require.Empty(t, badDels[0].TriggerKind)
	require.Empty(t, badDels[0].TriggerID)
	require.Empty(t, badDels[0].OccurrenceID)

	// C2 immediate fire hits original due time guard.
	immState := newMockPulseState(t)
	immScale := fastScale()
	immScale.PatchOrigDelay = 1 * time.Millisecond
	immScale.PatchEditDelay = 30 * time.Millisecond
	immSR, err := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/mock/pulse",
		Controller: &mockProcessController{state: immState},
		Scale:      immScale,
	})
	require.NoError(t, err)
	_, _, err = immSR.runC2(ctx)
	require.Error(t, err)
	closeQuietly(immSR.cb)

	// C5 recurring 400 with no runs recorded.
	c5State := newMockPulseState(t)
	c5State.forceNoRuns = true
	c5SR, err := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/mock/pulse",
		Controller: &mockProcessController{state: c5State},
		Scale:      fastScale(),
	})
	require.NoError(t, err)
	c5ShortCtx, c5ShortCancel := context.WithTimeout(ctx, 500*time.Millisecond)
	_, _, err = c5SR.runC5(c5ShortCtx)
	c5ShortCancel()
	require.ErrorContains(t, err, `expected run status "failed"`)
	closeQuietly(c5SR.cb)

	// C9 invalid JSON from Restate /deployments.
	badReplay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, wErr := io.WriteString(w, `{bad-json`); wErr != nil {
			return
		}
	}))
	t.Cleanup(badReplay.Close)
	_, err = c5SR.hasRestateDeployment(ctx, badReplay.URL)
	require.Error(t, err)
}

func TestRunC3ReusesRestatePortAndAdvertiseURL(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	st := newMockPulseState(t)
	ctrl := &mockProcessController{state: st}
	sr, err := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath:    "/mock/pulse",
		AdvertiseHost: "127.0.0.1",
		Controller:    ctrl,
		HTTPClient:    newLoopbackTestClient(t, time.Second),
		Publisher:     st,
		Scale:         fastScale(),
	})
	require.NoError(t, err)
	t.Cleanup(func() { closeQuietly(sr.cb) })

	_, _, err = sr.runC3(ctx)
	require.NoError(t, err)

	ctrl.mu.Lock()
	cfgs := append([]ReplicaConfig(nil), ctrl.startedCfgs...)
	ctrl.mu.Unlock()

	require.Len(t, cfgs, 3)
	require.Positive(t, cfgs[0].RestatePort)
	require.NotEmpty(t, cfgs[0].RestateAdvertiseURL)
	for i := 1; i < len(cfgs); i++ {
		require.Equal(t, cfgs[0].RestatePort, cfgs[i].RestatePort, "replica %d RestatePort mismatch", i+1)
		require.Equal(t, cfgs[0].RestateAdvertiseURL, cfgs[i].RestateAdvertiseURL, "replica %d RestateAdvertiseURL mismatch", i+1)
	}
}

func TestRunSuiteReplicaStartFailures(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	for _, tc := range []struct {
		name string
		nth  int
		call string
		want string
	}{
		{"c1_2nd_start", 2, "c1", "restart replica"},
		{"c3_2nd_start", 2, "c3", "restart after mid-kill"},
		{"c3_3rd_start", 3, "c3", "restart after post-kill"},
		{"c6_2nd_start", 2, "c6", "restart after downtime"},
		{"c8_2nd_start", 2, "c8", "start failed on nth call"},
	} {
		s := newMockPulseState(t)
		srNth, srErr := newSuiteRunner(ctx, SuiteConfig{
			BinaryPath: "/mock/pulse",
			Controller: &mockProcessController{state: s, failStartOnCall: tc.nth},
			HTTPClient: newLoopbackTestClient(t, time.Second),
			Publisher:  s,
			Scale:      fastScale(),
		})
		require.NoError(t, srErr)
		var runErr error
		switch tc.call {
		case "c1":
			_, _, runErr = srNth.runC1(ctx)
		case "c3":
			_, _, runErr = srNth.runC3(ctx)
		case "c6":
			_, _, runErr = srNth.runC6(ctx)
		case "c8":
			_, _, runErr = srNth.runC8(ctx)
		}
		closeQuietly(srNth.cb)
		require.ErrorContains(t, runErr, tc.want, tc.name)
	}
}

func TestScenarioTimeoutsAndCallbacks(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	// CallbackServer default FailStatus=0 falls back to 503.
	cs, csErr := NewCallbackServer(ctx)
	require.NoError(t, csErr)
	cs.SetRule("/default503", FaultRule{FailCount: 1})
	c := newLoopbackTestClient(t, time.Second)
	req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, cs.URL()+"/default503", bytes.NewBufferString(`{}`))
	require.NoError(t, reqErr)
	resp, doErr := c.Do(req)
	require.NoError(t, doErr)
	require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	require.NoError(t, resp.Body.Close())
	require.NoError(t, cs.Close())

	// C8 identical idempotency keys across schedules prevent WaitForUniqueDeliveries from completing.
	sameKeyState := newMockPulseState(t)
	sameKeyState.forceSameIdem = true
	sameKeySR, err := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/mock/pulse",
		Controller: &mockProcessController{state: sameKeyState},
		Publisher:  sameKeyState,
		Scale:      fastScale(),
	})
	require.NoError(t, err)
	sameKeyCtx, sameKeyCancel := context.WithTimeout(ctx, 250*time.Millisecond)
	_, _, err = sameKeySR.runC8(sameKeyCtx)
	sameKeyCancel()
	require.ErrorContains(t, err, "wait c8 schedules")
	closeQuietly(sameKeySR.cb)

	// C6/C7/C8 callback hang timeouts and C3 post-kill timeout.
	hangState := newMockPulseState(t)
	hangSR, err := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/mock/pulse",
		Controller: &mockProcessController{state: hangState},
		Publisher:  hangState,
		Scale:      fastScale(),
	})
	require.NoError(t, err)
	hangSR.cb.SetRule("/c6/oneshot", FaultRule{Hang: true})
	hangSR.cb.SetRule("/c8/watch", FaultRule{Hang: true})
	for _, fn := range []func(context.Context) (string, int, error){
		hangSR.runC6, hangSR.runC8,
	} {
		hCtx, hCancel := context.WithTimeout(ctx, 40*time.Millisecond)
		_, _, hErr := fn(hCtx)
		hCancel()
		require.Error(t, hErr)
	}
	closeQuietly(hangSR.cb)

	// C9 race failure, replay admin error, and replay callback timeout.
	c9RaceSR, err := newSuiteRunner(ctx, SuiteConfig{
		WorkspaceDir: t.TempDir(),
		BinaryPath:   "/mock/pulse",
		CmdRunner:    mockCmdRunner{err: errors.New("race failed")},
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	_, _, err = c9RaceSR.runC9(ctx)
	require.Error(t, err)
	closeQuietly(c9RaceSR.cb)

	errAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(errAdmin.Close)
	c9AdminSR, err := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath:              "/mock/pulse",
		RestateReplayAdminURL:   errAdmin.URL,
		RestateReplayIngressURL: errAdmin.URL,
		Controller:              &mockProcessController{state: newMockPulseState(t)},
		CmdRunner:               mockCmdRunner{},
		Scale:                   fastScale(),
	})
	require.NoError(t, err)
	_, _, err = c9AdminSR.runC9(ctx)
	require.Error(t, err)
	closeQuietly(c9AdminSR.cb)

	okAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, wErr := io.WriteString(w, `{"deployments":[{"id":"d1"}]}`); wErr != nil {
			return
		}
	}))
	t.Cleanup(okAdmin.Close)
	noDelC9 := newMockPulseState(t)
	noDelC9.noDeliveries = true
	c9TimeoutSR, err := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath:              "/mock/pulse",
		RestateReplayAdminURL:   okAdmin.URL,
		RestateReplayIngressURL: okAdmin.URL,
		Controller:              &mockProcessController{state: noDelC9},
		CmdRunner:               mockCmdRunner{},
		Scale:                   fastScale(),
	})
	require.NoError(t, err)
	shortC9, cancelC9 := context.WithTimeout(ctx, 40*time.Millisecond)
	defer cancelC9()
	_, _, err = c9TimeoutSR.runC9(shortC9)
	require.Error(t, err)
	closeQuietly(c9TimeoutSR.cb)
}

func newTestSuiteRunner(t *testing.T, st *mockPulseState, pub EventPublisher, scale ScaleConfig) *suiteRunner {
	t.Helper()
	sr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/mock/pulse",
		Controller: &mockProcessController{state: st},
		Publisher:  pub,
		Scale:      scale,
	})
	require.NoError(t, err)
	t.Cleanup(func() { closeQuietly(sr.cb) })
	return sr
}

func TestResolveMainPackageRelativeWorkspaceAndPolling(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	pkg, err := resolveMainPackage(ctx, mockCmdRunner{listOut: "store example.com/pulse/store\nmain example.com/pulse/cmd/pulse\n"}, "/ws")
	require.NoError(t, err)
	require.Equal(t, "example.com/pulse/cmd/pulse", pkg)

	_, err = resolveMainPackage(ctx, mockCmdRunner{listOut: "store example.com/pulse/store\n"}, "/ws")
	require.ErrorContains(t, err, "no main package")

	_, err = resolveMainPackage(ctx, mockCmdRunner{listOut: "main example.com/a\nmain example.com/b\n"}, "/ws")
	require.ErrorContains(t, err, "multiple main packages")

	pkg, err = resolveMainPackage(ctx, mockCmdRunner{listOut: "main example.com/pulse\nmain example.com/pulse/cmd/pulse\n"}, "/ws")
	require.NoError(t, err)
	require.Equal(t, "example.com/pulse/cmd/pulse", pkg)

	_, err = resolveMainPackage(ctx, mockCmdRunner{listOut: "main example.com/pulse/cmd/a\nmain example.com/pulse/cmd/b\n"}, "/ws")
	require.ErrorContains(t, err, "multiple main packages")

	_, err = resolveMainPackage(ctx, mockCmdRunner{listErr: errors.New("go list failed")}, "/ws")
	require.ErrorContains(t, err, "list packages")

	// Relative WorkspaceDir resolves to an absolute binPath and skips discovery when PackagePath is set.
	var recordedCalls [][]string
	relSR, err := newSuiteRunner(ctx, SuiteConfig{
		WorkspaceDir: ".",
		PackagePath:  "./cmd/pulse",
		CmdRunner:    mockCmdRunner{listErr: errors.New("discovery should be skipped"), calls: &recordedCalls},
	})
	require.NoError(t, err)
	t.Cleanup(func() { closeQuietly(relSR.cb) })
	require.True(t, filepath.IsAbs(relSR.binPath))
	require.True(t, filepath.IsAbs(relSR.cfg.WorkspaceDir))
	require.Len(t, recordedCalls, 1)
	require.Equal(t, []string{"go", "build", "-o", relSR.binPath, "./cmd/pulse"}, recordedCalls[0])

	_, err = newSuiteRunner(ctx, SuiteConfig{
		WorkspaceDir: t.TempDir(),
		CmdRunner:    mockCmdRunner{listErr: errors.New("list fail")},
	})
	require.ErrorContains(t, err, "list packages")

	// assertRunsPresent polls until the expected run status appears.
	var calls int
	var mu sync.Mutex
	pollSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		calls++
		cur := calls
		mu.Unlock()
		if cur < 2 {
			_, _ = io.WriteString(w, `[]`)
			return
		}
		_, _ = io.WriteString(w, `[{"run_id":"r1","schedule_id":"s1","status":"failed"}]`)
	}))
	t.Cleanup(pollSrv.Close)

	pollSR := newTestSuiteRunner(t, newMockPulseState(t), nil, fastScale())
	count, err := pollSR.assertRunsPresent(ctx, pollSrv.URL, "s1", statusFailed)
	require.NoError(t, err)
	require.Equal(t, 1, count)

	neverSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `[]`)
	}))
	t.Cleanup(neverSrv.Close)
	shortPollCtx, shortPollCancel := context.WithTimeout(ctx, 80*time.Millisecond)
	defer shortPollCancel()
	_, err = pollSR.assertRunsPresent(shortPollCtx, neverSrv.URL, "s1", statusFailed)
	require.Error(t, err)

	dupWatch := newMockPulseState(t)
	dupWatch.forceDupWatch = true
	dupWatchSR := newTestSuiteRunner(t, dupWatch, dupWatch, fastScale())
	_, _, err = dupWatchSR.runC6(ctx)
	require.ErrorContains(t, err, "one_shot watch delivery")
	_, _, err = dupWatchSR.runC8(ctx)
	require.ErrorContains(t, err, "unexpected watch event delivery")
}

func TestScaleConfigDefaults(t *testing.T) {
	t.Parallel()
	d := ScaleConfig{}.withDefaults()
	require.Equal(t, 25*time.Second, d.HangTimeoutMaxWait)
	require.Equal(t, 2*time.Second, d.OneShotDelay)
	require.Equal(t, 1500*time.Millisecond, d.DueSkewTolerance)
	require.Equal(t, "2", d.RetryAfterSeconds)
	require.Equal(t, 1500*time.Millisecond, d.RetryAfterMinWait)
	require.Equal(t, 15*time.Second, d.SlowCallbackDelay)
	require.Equal(t, 120*time.Second, d.ScenarioTimeout)
}
