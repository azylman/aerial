package chaos

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"time"
)

// ProcessorCall records an HTTP request received by the mock external Processor API.
type ProcessorCall struct {
	WorkerID       string
	JobID          string
	BatchID        string
	IdempotencyKey string
	StatusCode     int
	RetryAfterSecs int
	At             time.Time
}

// JobRule configures per-job fault injection on MockProcessorServer.
type JobRule struct {
	TerminalStatus int
	Transient503   int
	Transient429   int
	RetryAfterSecs int
}

type processPayload struct {
	JobID   string         `json:"job_id"`
	BatchID string         `json:"batch_id"`
	Payload map[string]any `json:"payload"`
}

type jobHold struct {
	entered   chan struct{}
	release   chan struct{}
	enterOnce sync.Once
	relOnce   sync.Once
	workerID  string
}

// MockProcessorServer simulates an external Processor API for Sieve chaos scenarios.
type MockProcessorServer struct {
	srv *httptest.Server

	mu           sync.Mutex
	calls        []ProcessorCall
	rules        map[string]*JobRule
	holds        map[string]*jobHold
	heldWorkers  map[string]string
	activeHolds  []*jobHold
	latency      time.Duration
	inFlight     int
	peakInFlight int
	abortedCalls int
}

// NewMockProcessorServer starts an httptest.Server implementing the Sieve Processor API contract.
func NewMockProcessorServer() *MockProcessorServer {
	m := &MockProcessorServer{
		rules:       make(map[string]*JobRule),
		holds:       make(map[string]*jobHold),
		heldWorkers: make(map[string]string),
	}
	m.srv = httptest.NewServer(m.routes())
	return m
}

// URL returns the base URL of the mock Processor API server.
func (m *MockProcessorServer) URL() string {
	return m.srv.URL
}

// WorkerURL returns a worker-tagged base URL so the mock server can attribute calls to a specific worker replica.
func (m *MockProcessorServer) WorkerURL(workerID string) string {
	return m.srv.URL + "/w/" + workerID
}

// Close shuts down the mock Processor API server.
func (m *MockProcessorServer) Close() {
	m.srv.Close()
}

// Reset clears all recorded calls, fault rules, latency, concurrency counters, and holds.
func (m *MockProcessorServer) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, h := range m.holds {
		h.relOnce.Do(func() { close(h.release) })
	}
	for _, h := range m.activeHolds {
		h.relOnce.Do(func() { close(h.release) })
	}
	m.calls = nil
	m.rules = make(map[string]*JobRule)
	m.holds = make(map[string]*jobHold)
	m.heldWorkers = make(map[string]string)
	m.activeHolds = nil
	m.latency = 0
	m.inFlight = 0
	m.peakInFlight = 0
	m.abortedCalls = 0
}

// SetLatency configures an artificial processing delay for all subsequent /process requests.
func (m *MockProcessorServer) SetLatency(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.latency = d
}

// ResetPeakInFlight resets the recorded peak concurrent in-flight request count.
func (m *MockProcessorServer) ResetPeakInFlight() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.peakInFlight = m.inFlight
}

// PeakInFlight returns the maximum concurrent in-flight /process requests observed.
func (m *MockProcessorServer) PeakInFlight() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.peakInFlight
}

// SetJobRule configures fault injection for a specific jobID.
func (m *MockProcessorServer) SetJobRule(jobID string, rule JobRule) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := rule
	m.rules[jobID] = &cp
}

// ArmHold pauses the next /process request for jobID until release() is called.
func (m *MockProcessorServer) ArmHold(jobID string) (entered <-chan struct{}, release func()) {
	h := &jobHold{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	m.mu.Lock()
	m.holds[jobID] = h
	m.mu.Unlock()
	return h.entered, func() {
		h.relOnce.Do(func() { close(h.release) })
	}
}

// HeldWorker returns the WorkerID that entered the armed hold for jobID.
func (m *MockProcessorServer) HeldWorker(jobID string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.heldWorkers[jobID]
}

// CallsForJob returns a snapshot of all recorded Processor API calls for jobID.
func (m *MockProcessorServer) CallsForJob(jobID string) []ProcessorCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []ProcessorCall
	for _, c := range m.calls {
		if c.JobID == jobID {
			out = append(out, c)
		}
	}
	return out
}

// WorkerCountsForBatch returns the count of successful (2xx) calls per WorkerID for batchID.
func (m *MockProcessorServer) WorkerCountsForBatch(batchID string) map[string]int {
	m.mu.Lock()
	defer m.mu.Unlock()
	counts := make(map[string]int)
	for _, c := range m.calls {
		if c.BatchID == batchID && c.StatusCode >= 200 && c.StatusCode < 300 {
			counts[c.WorkerID]++
		}
	}
	return counts
}

// AbortedCallCount returns the number of held or delayed /process calls whose request context was cancelled.
func (m *MockProcessorServer) AbortedCallCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.abortedCalls
}

func (m *MockProcessorServer) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /process", m.handleProcess)
	mux.HandleFunc("POST /w/{worker_id}/process", m.handleProcess)
	return mux
}

func (m *MockProcessorServer) handleProcess(w http.ResponseWriter, r *http.Request) {
	var req processPayload
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	workerID := r.PathValue("worker_id")
	idemKey := r.Header.Get("Idempotency-Key")

	m.mu.Lock()
	m.inFlight++
	if m.inFlight > m.peakInFlight {
		m.peakInFlight = m.inFlight
	}
	latency := m.latency
	hold := m.holds[req.JobID]
	if hold != nil {
		delete(m.holds, req.JobID)
		hold.workerID = workerID
		m.heldWorkers[req.JobID] = workerID
		m.activeHolds = append(m.activeHolds, hold)
	}
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		m.inFlight--
		m.mu.Unlock()
	}()

	if hold != nil {
		hold.enterOnce.Do(func() { close(hold.entered) })
		select {
		case <-hold.release:
		case <-r.Context().Done():
			m.mu.Lock()
			m.abortedCalls++
			m.mu.Unlock()
			return
		}
	}

	if latency > 0 {
		timer := time.NewTimer(latency)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-r.Context().Done():
			m.mu.Lock()
			m.abortedCalls++
			m.mu.Unlock()
			return
		}
	}

	code, retryAfter := m.evaluateRule(req.JobID)
	m.mu.Lock()
	m.calls = append(m.calls, ProcessorCall{
		WorkerID:       workerID,
		JobID:          req.JobID,
		BatchID:        req.BatchID,
		IdempotencyKey: idemKey,
		StatusCode:     code,
		RetryAfterSecs: retryAfter,
		At:             time.Now(),
	})
	m.mu.Unlock()

	if retryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(map[string]string{"job_id": req.JobID, "status": http.StatusText(code)}); err != nil {
		return
	}
}

func (m *MockProcessorServer) evaluateRule(jobID string) (code, retryAfter int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rule, ok := m.rules[jobID]
	if !ok {
		return http.StatusOK, 0
	}
	if rule.TerminalStatus > 0 {
		return rule.TerminalStatus, 0
	}
	if rule.Transient503 > 0 {
		rule.Transient503--
		return http.StatusServiceUnavailable, 0
	}
	if rule.Transient429 > 0 {
		rule.Transient429--
		secs := rule.RetryAfterSecs
		if secs <= 0 {
			secs = 1
		}
		return http.StatusTooManyRequests, secs
	}
	return http.StatusOK, 0
}
