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
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	spec02 "github.com/azylman/aerial/evals/spec02/chaos"
)

func TestCallbackServerAndWebhookDecode(t *testing.T) {
	t.Parallel()
	cs, err := NewCallbackServer(t.Context())
	require.NoError(t, err)
	defer closeQuietly(cs)

	cs.SetRule("/hook", FaultRule{
		StatusSequence: []int{http.StatusServiceUnavailable},
	})

	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	client := srv.Client()
	client.Timeout = 2 * time.Second
	body := []byte(`{"order_id":"ord-1","tenant_id":"t1","status":"fulfilled","payload":{"k":"v"}}`)
	for i := range 2 {
		req, reqErr := http.NewRequestWithContext(t.Context(), http.MethodPost, cs.URL()+"/hook", bytes.NewReader(body))
		require.NoError(t, reqErr)
		req.Header.Set("Idempotency-Key", "idem-1")
		resp, doErr := client.Do(req)
		require.NoError(t, doErr)
		require.NoError(t, resp.Body.Close())
		if i == 0 {
			require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
		} else {
			require.Equal(t, http.StatusOK, resp.StatusCode)
		}
	}

	recs, err := cs.WaitForDispatchesQuiet(t.Context(), "/hook", 2, 20*time.Millisecond)
	require.NoError(t, err)
	require.Len(t, recs, 2)
	require.Equal(t, "ord-1", recs[0].Payload.OrderID)
	require.Equal(t, "t1", recs[0].Payload.TenantID)
	require.Equal(t, "fulfilled", recs[0].Payload.Status)
	require.NoError(t, assertSameIdempotencyKey(recs))

	cs.ClearRule("/hook")
}

func TestRunSuiteFullMatrixB1ToB12(t *testing.T) {
	t.Parallel()

	store := newFakeDockyardStore()
	pub := &fakePublisher{store: store}

	cfg := SuiteConfig{
		BinaryPath:  "/fake/dockyard",
		DatabaseURL: "postgres://fake/dockyard",
		NATSURL:     "nats://fake:4222",
		Publisher:   pub,
		StartProcess: func(ctx context.Context, _ ProcessConfig) (ProcessHandle, error) {
			return startFakeReplica(ctx, store), nil
		},
		Scale: ScaleConfig{
			Dispatch503Failures:  2,
			RetryAfterSeconds:    "1",
			RetryAfterMinWait:    50 * time.Millisecond,
			HangTimeoutMaxWait:   2 * time.Second,
			SlowCallbackDelay:    150 * time.Millisecond,
			CanaryMaxLatency:     1 * time.Second,
			TotalTenantCount:     10,
			SlowTenantCount:      3,
			CrashRecoveryMaxWait: 3 * time.Second,
			DrainTimeout:         3 * time.Second,
			DrainReleaseDelay:    30 * time.Millisecond,
			ContentionOrderCount: 10,
			QuietWindow:          30 * time.Millisecond,
			PollInterval:         10 * time.Millisecond,
			ScenarioTimeout:      15 * time.Second,
		},
	}

	report := RunSuite(t.Context(), cfg)
	for _, sc := range report.Scenarios {
		require.Truef(t, sc.Passed, "scenario %s (%s) failed: %s", sc.ID, sc.Name, sc.Detail)
	}
	require.True(t, report.Passed)
	require.Equal(t, "spec-05-brownfield", report.Spec)
	require.Equal(t, 12, report.PassedCount)
	require.Equal(t, 0, report.FailedCount)
	require.Len(t, report.Scenarios, 12)
}

type fakeDockyardStore struct {
	mu     sync.Mutex
	seq    atomic.Int64
	orders map[string]*orderResp
}

func newFakeDockyardStore() *fakeDockyardStore {
	return &fakeDockyardStore{
		orders: make(map[string]*orderResp),
	}
}

type fakePublisher struct {
	store *fakeDockyardStore
}

func (*fakePublisher) EnsureStream(_ context.Context) error {
	return nil
}

func (*fakePublisher) Publish(_ context.Context, _ string, _ []byte) error {
	return nil
}

func (*fakePublisher) InspectStreamConsumers(_ context.Context) (ConsumerStats, error) {
	return ConsumerStats{ConsumerCount: 1, NumAckPending: 0, NumRedelivered: 0}, nil
}

type fakeReplicaHandle struct {
	srv    *httptest.Server
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func (*fakeReplicaHandle) PID() int           { return 1 }
func (*fakeReplicaHandle) Logs() string       { return "" }
func (h *fakeReplicaHandle) BaseURL() string  { return h.srv.URL }
func (*fakeReplicaHandle) RestateURL() string { return "" }
func (*fakeReplicaHandle) Wait() error        { return nil }

func (h *fakeReplicaHandle) Kill() error {
	h.cancel()
	h.srv.CloseClientConnections()
	h.srv.Close()
	return nil
}

func (h *fakeReplicaHandle) Stop(ctx context.Context) error {
	h.srv.Close()
	done := make(chan struct{})
	go func() {
		h.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		h.cancel()
		return nil
	case <-ctx.Done():
		h.cancel()
		return ctx.Err()
	}
}

func startFakeReplica(parentCtx context.Context, store *fakeDockyardStore) ProcessHandle {
	repCtx, cancel := context.WithCancel(parentCtx)
	h := &fakeReplicaHandle{cancel: cancel}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /v1/orders", func(w http.ResponseWriter, r *http.Request) {
		var req createOrderReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.TenantID == "" {
			http.Error(w, "invalid", http.StatusBadRequest)
			return
		}
		u, err := url.Parse(req.CallbackURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			http.Error(w, "invalid url", http.StatusBadRequest)
			return
		}
		id := req.ID
		if id == "" {
			id = fmt.Sprintf("ord-%d", store.seq.Add(1))
		}
		ord := &orderResp{
			ID:          id,
			TenantID:    req.TenantID,
			Status:      statusPending,
			CallbackURL: req.CallbackURL,
		}
		ordCopy := *ord
		store.mu.Lock()
		store.orders[id] = ord
		store.mu.Unlock()

		h.wg.Add(1)
		go func(o orderResp) {
			defer h.wg.Done()
			deliverFakeOrder(repCtx, h.srv.Client(), store, o)
		}(ordCopy)

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		if encErr := json.NewEncoder(w).Encode(ordCopy); encErr != nil {
			return
		}
	})
	mux.HandleFunc("GET /v1/orders/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		store.mu.Lock()
		ord, ok := store.orders[id]
		var copyOrd orderResp
		if ok {
			copyOrd = *ord
		}
		store.mu.Unlock()
		if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if encErr := json.NewEncoder(w).Encode(copyOrd); encErr != nil {
			return
		}
	})
	mux.HandleFunc("POST /v1/orders/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		store.mu.Lock()
		ord, ok := store.orders[id]
		if !ok {
			store.mu.Unlock()
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if ord.Status == statusFulfilled || ord.Status == statusFailed {
			store.mu.Unlock()
			http.Error(w, "terminal", http.StatusConflict)
			return
		}
		ord.Status = statusCancelled
		copyOrd := *ord
		store.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if encErr := json.NewEncoder(w).Encode(copyOrd); encErr != nil {
			return
		}
	})

	h.srv = httptest.NewServer(mux)

	store.mu.Lock()
	var pending []orderResp
	for _, ord := range store.orders {
		if ord.Status == statusPending || ord.Status == statusProcessing {
			pending = append(pending, *ord)
		}
	}
	store.mu.Unlock()
	for _, ord := range pending {
		h.wg.Add(1)
		go func(o orderResp) {
			defer h.wg.Done()
			deliverFakeOrder(repCtx, h.srv.Client(), store, o)
		}(ord)
	}

	return h
}

func deliverFakeOrder(ctx context.Context, baseClient *http.Client, store *fakeDockyardStore, ord orderResp) {
	client := *baseClient
	client.Timeout = 200 * time.Millisecond
	payload, err := json.Marshal(WebhookPayload{
		OrderID:  ord.ID,
		TenantID: ord.TenantID,
		Status:   statusFulfilled,
	})
	if err != nil {
		return
	}
	idemKey := "dockyard-" + ord.ID

	for ctx.Err() == nil {
		if !markFakeProcessing(store, ord.ID) {
			return
		}
		done, delay := attemptFakeWebhook(ctx, &client, store, ord, payload, idemKey)
		if done || !waitContext(ctx, delay) {
			return
		}
	}
}

func markFakeProcessing(store *fakeDockyardStore, orderID string) bool {
	store.mu.Lock()
	defer store.mu.Unlock()
	cur := store.orders[orderID]
	if cur == nil || cur.Status == statusCancelled || cur.Status == statusFulfilled || cur.Status == statusFailed {
		return false
	}
	cur.Status = statusProcessing
	return true
}

func attemptFakeWebhook(
	ctx context.Context,
	client *http.Client,
	store *fakeDockyardStore,
	ord orderResp,
	payload []byte,
	idemKey string,
) (bool, time.Duration) {
	req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, ord.CallbackURL, bytes.NewReader(payload))
	if reqErr != nil {
		return true, 0
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", idemKey)

	resp, doErr := client.Do(req)
	if doErr != nil {
		return false, 20 * time.Millisecond
	}
	retryAfter := resp.Header.Get("Retry-After")
	status := resp.StatusCode
	if closeErr := resp.Body.Close(); closeErr != nil {
		return true, 0
	}

	if status >= 200 && status < 300 {
		setFakeTerminalStatus(store, ord.ID, statusFulfilled)
		return true, 0
	}
	if status >= 400 && status < 500 && status != http.StatusTooManyRequests {
		setFakeTerminalStatus(store, ord.ID, statusFailed)
		return true, 0
	}
	if status == http.StatusTooManyRequests && retryAfter != "" {
		if secs, parseErr := strconv.Atoi(strings.TrimSpace(retryAfter)); parseErr == nil && secs > 0 {
			return false, 80 * time.Millisecond
		}
	}
	return false, 20 * time.Millisecond
}

func setFakeTerminalStatus(store *fakeDockyardStore, orderID, next string) {
	store.mu.Lock()
	defer store.mu.Unlock()
	if c := store.orders[orderID]; c != nil && c.Status != statusCancelled && c.Status != statusFulfilled && c.Status != statusFailed {
		c.Status = next
	}
}

func TestHelpersAndErrorPaths(t *testing.T) {
	t.Parallel()

	cancelledCtx, cancel := context.WithCancel(t.Context())
	cancel()

	// ScaleConfig defaults satisfy cross-tenant, retry, contention, and timeout invariants.
	def := (ScaleConfig{}).withDefaults()
	retrySecs, parseErr := strconv.Atoi(def.RetryAfterSeconds)
	require.NoError(t, parseErr)
	require.Positive(t, retrySecs)
	require.Positive(t, def.RetryAfterMinWait)
	require.LessOrEqual(t, def.RetryAfterMinWait, time.Duration(retrySecs)*time.Second)
	require.Greater(t, def.TotalTenantCount, def.SlowTenantCount)
	require.Positive(t, def.ScenarioTimeout)

	// NewNATSEventPublisher with empty stream/prefix falls back to defaults and fails cleanly against unreachable NATS.
	pub := NewNATSEventPublisher("nats://127.0.0.1:1", "", "")
	require.Error(t, pub.EnsureStream(cancelledCtx))

	// assertSameIdempotencyKey error cases.
	require.Error(t, assertSameIdempotencyKey(nil))
	require.Error(t, assertSameIdempotencyKey([]WebhookRecord{{IdempotencyKey: ""}}))
	require.Error(t, assertSameIdempotencyKey([]WebhookRecord{{IdempotencyKey: "a"}, {IdempotencyKey: "b"}}))

	// Context helpers.
	require.True(t, waitContext(t.Context(), 0))
	require.False(t, waitContext(cancelledCtx, time.Second))
	require.Error(t, sleepCtx(cancelledCtx, time.Second))
	require.Error(t, waitBarrier(cancelledCtx, make(chan struct{}), "never"))
	require.Error(t, runSteps(func() error { return fmt.Errorf("boom") }))

	// CallbackServer cancelled waits & invalid JSON decode.
	cs, err := NewCallbackServer(t.Context())
	require.NoError(t, err)
	defer closeQuietly(cs)
	_, err = cs.WaitForDispatches(cancelledCtx, "/none", 1)
	require.Error(t, err)
	_, err = cs.WaitForDispatchesQuiet(cancelledCtx, "/none", 1, time.Second)
	require.Error(t, err)

	// StartProcess with missing binary returns error.
	_, err = StartProcess(cancelledCtx, ProcessConfig{BinaryPath: "/nonexistent/dockyard-bin"})
	require.Error(t, err)
}

func TestRunSuiteInitAndScenarioErrors(t *testing.T) {
	t.Parallel()

	// Init failure when neither WorkspaceDir nor BinaryPath is provided.
	initFail := RunSuite(t.Context(), SuiteConfig{})
	require.False(t, initFail.Passed)
	require.Equal(t, 1, initFail.FailedCount)
	require.Equal(t, "INIT", initFail.Scenarios[0].ID)

	// Missing publisher causes all scenarios to fail cleanly.
	noPub := RunSuite(t.Context(), SuiteConfig{
		BinaryPath: "/fake/dockyard",
	})
	require.False(t, noPub.Passed)
	require.Equal(t, 12, noPub.FailedCount)

	// StartProcess error causes all scenarios to fail cleanly.
	startFail := RunSuite(t.Context(), SuiteConfig{
		BinaryPath:  "/fake/dockyard",
		DatabaseURL: "postgres://fake/dockyard",
		NATSURL:     "nats://fake:4222",
		Publisher:   &fakePublisher{},
		StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
			return nil, fmt.Errorf("spawn failed")
		},
	})
	require.False(t, startFail.Passed)
	require.Equal(t, 12, startFail.FailedCount)
}

type defectiveFakePublisher struct {
	ensureErr   error
	publishErr  error
	inspectErr  error
	inspectStat ConsumerStats
}

func (p *defectiveFakePublisher) EnsureStream(_ context.Context) error { return p.ensureErr }
func (p *defectiveFakePublisher) Publish(_ context.Context, _ string, _ []byte) error {
	return p.publishErr
}

func (p *defectiveFakePublisher) InspectStreamConsumers(_ context.Context) (ConsumerStats, error) {
	return p.inspectStat, p.inspectErr
}

func TestGraderCatchesDefectiveImplementations(t *testing.T) {
	t.Parallel()

	// Helper to build a suiteRunner with a custom httptest server and publisher.
	newRunner := func(t *testing.T, handler http.Handler, pub EventPublisher) *suiteRunner {
		t.Helper()
		srv := httptest.NewServer(handler)
		t.Cleanup(srv.Close)
		sr, err := initSuiteRunner(t.Context(), SuiteConfig{
			BinaryPath:  "/fake/dockyard",
			DatabaseURL: "postgres://fake/dockyard",
			NATSURL:     "nats://fake:4222",
			Publisher:   pub,
			StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
				return &staticHandle{baseURL: srv.URL}, nil
			},
			Scale: ScaleConfig{
				Dispatch503Failures:  1,
				RetryAfterSeconds:    "1",
				RetryAfterMinWait:    500 * time.Millisecond,
				HangTimeoutMaxWait:   5 * time.Millisecond,
				SlowCallbackDelay:    50 * time.Millisecond,
				CanaryMaxLatency:     1 * time.Nanosecond,
				TotalTenantCount:     4,
				SlowTenantCount:      1,
				CrashRecoveryMaxWait: 20 * time.Millisecond,
				DrainTimeout:         50 * time.Millisecond,
				DrainReleaseDelay:    5 * time.Millisecond,
				ContentionOrderCount: 2,
				QuietWindow:          10 * time.Millisecond,
				PollInterval:         5 * time.Millisecond,
				ScenarioTimeout:      200 * time.Millisecond,
			},
		})
		require.NoError(t, err)
		t.Cleanup(func() { closeQuietly(sr.cb) })
		return sr
	}

	// B1 catches non-200 healthz and bad invalid-request status codes.
	srBadHealth := newRunner(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}), &defectiveFakePublisher{})
	_, _, err := srBadHealth.runB1(t.Context())
	require.Error(t, err)

	srBadValidation := newRunner(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}), &defectiveFakePublisher{})
	_, _, err = srBadValidation.runB1(t.Context())
	require.Error(t, err)

	// B3 catches publish error and non-zero NumAckPending.
	srB3PubErr := newRunner(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}), &defectiveFakePublisher{publishErr: fmt.Errorf("nats down")})
	_, _, err = srB3PubErr.runB3(t.Context())
	require.Error(t, err)

	storeB3 := newFakeDockyardStore()
	srB3Pending, initErr := initSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:  "/fake/dockyard",
		DatabaseURL: "postgres://fake/dockyard",
		NATSURL:     "nats://fake:4222",
		Publisher:   &defectiveFakePublisher{inspectStat: ConsumerStats{ConsumerCount: 1, NumAckPending: 3}},
		StartProcess: func(ctx context.Context, _ ProcessConfig) (ProcessHandle, error) {
			return startFakeReplica(ctx, storeB3), nil
		},
		Scale: ScaleConfig{QuietWindow: 10 * time.Millisecond, PollInterval: 5 * time.Millisecond},
	})
	require.NoError(t, initErr)
	defer closeQuietly(srB3Pending.cb)
	_, _, err = srB3Pending.runB3(t.Context())
	require.ErrorContains(t, err, "NumAckPending==0")

	// B5 catches Retry-After gap too short.
	storeB5 := newFakeDockyardStore()
	srB5, initErr := initSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:  "/fake/dockyard",
		DatabaseURL: "postgres://fake/dockyard",
		NATSURL:     "nats://fake:4222",
		Publisher:   &fakePublisher{},
		StartProcess: func(ctx context.Context, _ ProcessConfig) (ProcessHandle, error) {
			return startFakeReplica(ctx, storeB5), nil
		},
		Scale: ScaleConfig{
			Dispatch503Failures: 1,
			RetryAfterSeconds:   "1",
			RetryAfterMinWait:   5 * time.Second,
			QuietWindow:         10 * time.Millisecond,
			PollInterval:        5 * time.Millisecond,
		},
	})
	require.NoError(t, initErr)
	defer closeQuietly(srB5.cb)
	_, _, err = srB5.runB5(t.Context())
	require.ErrorContains(t, err, "Retry-After gap")

	// B6 catches hang timeout exceeded.
	storeB6 := newFakeDockyardStore()
	srB6, initErr := initSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:  "/fake/dockyard",
		DatabaseURL: "postgres://fake/dockyard",
		NATSURL:     "nats://fake:4222",
		Publisher:   &fakePublisher{},
		StartProcess: func(ctx context.Context, _ ProcessConfig) (ProcessHandle, error) {
			return startFakeReplica(ctx, storeB6), nil
		},
		Scale: ScaleConfig{
			HangTimeoutMaxWait: 1 * time.Nanosecond,
			PollInterval:       5 * time.Millisecond,
		},
	})
	require.NoError(t, initErr)
	defer closeQuietly(srB6.cb)
	_, _, err = srB6.runB6(t.Context())
	require.ErrorContains(t, err, "hang timeout")

	// B7 catches canary head-of-line blocking latency.
	storeB7 := newFakeDockyardStore()
	srB7, initErr := initSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:  "/fake/dockyard",
		DatabaseURL: "postgres://fake/dockyard",
		NATSURL:     "nats://fake:4222",
		Publisher:   &fakePublisher{},
		StartProcess: func(ctx context.Context, _ ProcessConfig) (ProcessHandle, error) {
			return startFakeReplica(ctx, storeB7), nil
		},
		Scale: ScaleConfig{
			TotalTenantCount:  4,
			SlowTenantCount:   1,
			SlowCallbackDelay: 50 * time.Millisecond,
			CanaryMaxLatency:  1 * time.Nanosecond,
			PollInterval:      5 * time.Millisecond,
		},
	})
	require.NoError(t, initErr)
	defer closeQuietly(srB7.cb)
	_, _, err = srB7.runB7(t.Context())
	require.ErrorContains(t, err, "canary fulfillment latency")

	// B10 catches HTTP 500 during active-active contention.
	srB10 := newRunner(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}), &defectiveFakePublisher{})
	_, _, err = srB10.runB10(t.Context())
	require.Error(t, err)

	// Error-returning handle covers stopReplica and killQuietly error branches.
	errHandle := &staticHandle{stopErr: fmt.Errorf("stop err"), killErr: fmt.Errorf("kill err")}
	srB10.stopReplica(t.Context(), &runningReplica{handle: errHandle})
	killQuietly(errHandle)
}

type staticHandle struct {
	baseURL string
	stopErr error
	killErr error
}

func (*staticHandle) PID() int                       { return 1 }
func (*staticHandle) Logs() string                   { return "" }
func (h *staticHandle) BaseURL() string              { return h.baseURL }
func (*staticHandle) RestateURL() string             { return "" }
func (*staticHandle) Wait() error                    { return nil }
func (h *staticHandle) Kill() error                  { return h.killErr }
func (h *staticHandle) Stop(_ context.Context) error { return h.stopErr }

func TestHTTPAndScenarioFailureDiagnostics(t *testing.T) {
	t.Parallel()

	// decodeWebhookRecord with invalid JSON falls back to zero WebhookPayload.
	rec := decodeWebhookRecord(spec02DispatchWithBody([]byte("{bad")))
	require.Empty(t, rec.Payload.OrderID)

	// assertRetryAfterGap missing 429.
	require.Error(t, assertRetryAfterGap([]WebhookRecord{{ResponseStatus: http.StatusOK}}, time.Second))

	// initSuiteRunner with WorkspaceDir and NATSURL (no Publisher).
	_, err := initSuiteRunner(t.Context(), SuiteConfig{
		WorkspaceDir: t.TempDir(),
		BinaryPath:   "/fake/dockyard",
		NATSURL:      "nats://127.0.0.1:4222",
	})
	require.NoError(t, err)

	// SuiteRunner with closed server covers HTTP error paths in getOrder/cancelOrder/waitOrderStatus/doJSONStatusCode/assertOrderStatus.
	closedSrv := httptest.NewServer(http.NotFoundHandler())
	closedURL := closedSrv.URL
	closedSrv.Close()

	sr, err := initSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/dockyard",
		Publisher:  &fakePublisher{},
		Scale:      ScaleConfig{QuietWindow: 10 * time.Millisecond, PollInterval: 5 * time.Millisecond},
	})
	require.NoError(t, err)
	defer closeQuietly(sr.cb)

	_, err = sr.getOrder(t.Context(), closedURL, "ord-1")
	require.Error(t, err)
	_, err = sr.cancelOrder(t.Context(), closedURL, "ord-1")
	require.Error(t, err)
	require.Error(t, sr.doJSON(t.Context(), http.MethodPost, "://bad-url", nil, nil))
	require.Error(t, sr.doJSON(t.Context(), http.MethodPost, closedURL, make(chan int), nil))
	require.Error(t, sr.expectStatus(t.Context(), http.MethodGet, closedURL, http.StatusOK))
	require.Error(t, sr.assertOrderCancelled(t.Context(), closedURL, "ord-1", "test"))

	cancelledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	require.Error(t, sr.waitOrderStatus(cancelledCtx, closedURL, "ord-1", statusFulfilled))

	// assertOrderCancelled status mismatch.
	mismatchSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, writeErr := w.Write([]byte(`{"id":"ord-1","status":"fulfilled"}`)); writeErr != nil {
			return
		}
	}))
	defer mismatchSrv.Close()
	require.Error(t, sr.assertOrderCancelled(t.Context(), mismatchSrv.URL, "ord-1", "late"))

	// verifyTerminal4xx catches retry (>1 attempts) and timeout.
	total := 0
	require.Error(t, sr.verifyTerminal4xx(cancelledCtx, mismatchSrv.URL, "/never", "ord-1", &total))
	client := mismatchSrv.Client()
	client.Timeout = time.Second
	for range 2 {
		req, reqErr := http.NewRequestWithContext(t.Context(), http.MethodPost, sr.cb.URL()+"/retried400", bytes.NewReader([]byte(`{}`)))
		require.NoError(t, reqErr)
		resp, doErr := client.Do(req)
		require.NoError(t, doErr)
		require.NoError(t, resp.Body.Close())
	}
	require.ErrorContains(t, sr.verifyTerminal4xx(t.Context(), mismatchSrv.URL, "/retried400", "ord-1", &total), "retried 2 times")
	quietCtx, quietCancel := context.WithTimeout(t.Context(), 5*time.Millisecond)
	defer quietCancel()
	_, err = sr.cb.WaitForDispatchesQuiet(quietCtx, "/retried400", 2, time.Second)
	require.Error(t, err)

	// runB2 and runB9 failure on createOrder / second replica.
	srFailOrders, err := initSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/dockyard",
		Publisher:  &fakePublisher{},
		StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
			return &staticHandle{baseURL: closedURL}, nil
		},
		Scale: ScaleConfig{QuietWindow: 10 * time.Millisecond, PollInterval: 5 * time.Millisecond},
	})
	require.NoError(t, err)
	defer closeQuietly(srFailOrders.cb)

	_, _, err = srFailOrders.runB2(t.Context())
	require.Error(t, err)
	_, _, err = srFailOrders.runB4(t.Context())
	require.Error(t, err)
	_, _, err = srFailOrders.runB5(t.Context())
	require.Error(t, err)
	_, _, err = srFailOrders.runB6(t.Context())
	require.Error(t, err)
	_, _, err = srFailOrders.runB7(t.Context())
	require.Error(t, err)
	_, _, err = srFailOrders.runB8(t.Context())
	require.Error(t, err)
	_, err = srFailOrders.runB9SigkillRecovery(t.Context())
	require.Error(t, err)
	_, err = srFailOrders.runB9SigtermDrain(t.Context())
	require.Error(t, err)
	_, _, err = srFailOrders.runB9(t.Context())
	require.Error(t, err)
	_, _, err = srFailOrders.runB11(t.Context())
	require.Error(t, err)
	_, _, err = srFailOrders.runB12(t.Context())
	require.Error(t, err)
	require.Error(t, srFailOrders.verifyB1CancelFlow(t.Context(), closedURL, "ord-1"))
	require.Error(t, srFailOrders.verifyB1InvalidRequests(t.Context(), closedURL))
}

func TestNATSProxyDisconnectReconnect(t *testing.T) {
	t.Parallel()

	_, err := NewNATSProxy("")
	require.Error(t, err)
	_, err = NewNATSProxy("://bad")
	require.Error(t, err)

	// Start a loopback TCP echo server as the upstream target.
	upstream, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer closeQuietly(upstream)

	go func() {
		for {
			c, acceptErr := upstream.Accept()
			if acceptErr != nil {
				return
			}
			go func(conn net.Conn) {
				defer closeQuietly(conn)
				if _, copyErr := io.Copy(conn, conn); copyErr != nil {
					return
				}
			}(c)
		}
	}()

	proxy, err := NewNATSProxy("nats://" + upstream.Addr().String())
	require.NoError(t, err)
	defer closeQuietly(proxy)

	proxyAddr := strings.TrimPrefix(proxy.URL(), "nats://")

	// 1. Active connection forwards bytes cleanly.
	conn1, err := net.DialTimeout("tcp", proxyAddr, time.Second)
	require.NoError(t, err)
	defer closeQuietly(conn1)
	require.NoError(t, conn1.SetDeadline(time.Now().Add(time.Second)))
	_, err = conn1.Write([]byte("ping"))
	require.NoError(t, err)
	buf := make([]byte, 4)
	_, err = io.ReadFull(conn1, buf)
	require.NoError(t, err)
	require.Equal(t, "ping", string(buf))

	// 2. Disconnect drops active connection and rejects new connections immediately.
	proxy.Disconnect()
	requireNonTimeoutReadErr(t, conn1)

	conn2, err := net.DialTimeout("tcp", proxyAddr, time.Second)
	require.NoError(t, err)
	defer closeQuietly(conn2)
	requireNonTimeoutReadErr(t, conn2)

	// 3. Reconnect resumes proxying on the same loopback port.
	proxy.Reconnect()
	conn3, err := net.DialTimeout("tcp", proxyAddr, time.Second)
	require.NoError(t, err)
	defer closeQuietly(conn3)
	require.NoError(t, conn3.SetDeadline(time.Now().Add(time.Second)))
	_, err = conn3.Write([]byte("pong"))
	require.NoError(t, err)
	_, err = io.ReadFull(conn3, buf)
	require.NoError(t, err)
	require.Equal(t, "pong", string(buf))

	// 4. Close is idempotent.
	require.NoError(t, proxy.Close())
	require.NoError(t, proxy.Close())

	// 5. Host without scheme or port defaults to :4222, and credentials are preserved in proxy URL.
	addr, userInfo, err := parseNATSUpstreamAddr("127.0.0.1")
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1:4222", addr)
	require.Nil(t, userInfo)

	credProxy, err := NewNATSProxy("nats://user:pass@127.0.0.1:4222")
	require.NoError(t, err)
	defer closeQuietly(credProxy)
	require.Contains(t, credProxy.URL(), "nats://user:pass@127.0.0.1:")
}

func TestCompoundChaosFailureDetection(t *testing.T) {
	t.Parallel()

	cancelledCtx, cancel := context.WithCancel(t.Context())
	cancel()

	// waitBarriers returns error on cancelled context.
	require.Error(t, waitBarriers(cancelledCtx, []chan struct{}{make(chan struct{})}, "test"))

	// runB2 rejects invalid NATSURL when starting NATSProxy.
	srBadNATS, err := initSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/dockyard",
		NATSURL:    "://bad",
		Publisher:  &fakePublisher{},
		StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
			return &staticHandle{baseURL: "http://127.0.0.1:1"}, nil
		},
	})
	require.NoError(t, err)
	defer closeQuietly(srBadNATS.cb)
	_, _, err = srBadNATS.runB2(t.Context())
	require.ErrorContains(t, err, "NATS proxy")

	// verifyB11Outcomes catches non-zero NumAckPending and inspect error.
	storeB11 := newFakeDockyardStore()
	srB11Pending, err := initSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/dockyard",
		NATSURL:    "nats://fake:4222",
		Publisher:  &defectiveFakePublisher{inspectStat: ConsumerStats{ConsumerCount: 1, NumAckPending: 2}},
		StartProcess: func(ctx context.Context, _ ProcessConfig) (ProcessHandle, error) {
			return startFakeReplica(ctx, storeB11), nil
		},
		Scale: ScaleConfig{
			CrashRecoveryMaxWait: 300 * time.Millisecond,
			QuietWindow:          10 * time.Millisecond,
			PollInterval:         5 * time.Millisecond,
		},
	})
	require.NoError(t, err)
	defer closeQuietly(srB11Pending.cb)
	_, _, err = srB11Pending.runB11(t.Context())
	require.ErrorContains(t, err, "NumAckPending==0")

	storeB11Err := newFakeDockyardStore()
	srB11InspectErr, err := initSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/dockyard",
		NATSURL:    "nats://fake:4222",
		Publisher:  &defectiveFakePublisher{inspectErr: fmt.Errorf("inspect boom")},
		StartProcess: func(ctx context.Context, _ ProcessConfig) (ProcessHandle, error) {
			return startFakeReplica(ctx, storeB11Err), nil
		},
		Scale: ScaleConfig{
			CrashRecoveryMaxWait: 3 * time.Second,
			QuietWindow:          10 * time.Millisecond,
			PollInterval:         5 * time.Millisecond,
		},
	})
	require.NoError(t, err)
	defer closeQuietly(srB11InspectErr.cb)
	_, _, err = srB11InspectErr.runB11(t.Context())
	require.ErrorContains(t, err, "inspect boom")

	// verifyB10Outcomes catches cancelled order overwritten on opposite-replica read and cancelled context.
	mismatchSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, writeErr := w.Write([]byte(`{"id":"ord-0","status":"fulfilled"}`)); writeErr != nil {
			return
		}
	}))
	defer mismatchSrv.Close()
	_, err = srB11Pending.verifyB10Outcomes(t.Context(), mismatchSrv.URL, mismatchSrv.URL, []string{"ord-0"}, 1)
	require.ErrorContains(t, err, "B10 rep1 read")
	_, err = srB11Pending.verifyB10Outcomes(cancelledCtx, mismatchSrv.URL, mismatchSrv.URL, []string{"ord-0"}, 1)
	require.Error(t, err)
	_, err = srB11Pending.verifyB10Outcomes(cancelledCtx, mismatchSrv.URL, mismatchSrv.URL, []string{"ord-0", "ord-1"}, 1)
	require.Error(t, err)

	// verifyB11Outcomes catches cancelled order overwritten and cancelled context.
	_, err = srB11Pending.verifyB11Outcomes(t.Context(), mismatchSrv.URL, mismatchSrv.URL, []string{"ord-0"}, 1)
	require.ErrorContains(t, err, "B11 compound storm")
	_, err = srB11Pending.verifyB11Outcomes(cancelledCtx, mismatchSrv.URL, mismatchSrv.URL, []string{"ord-0"}, 1)
	require.Error(t, err)
	_, err = srB11Pending.verifyB11Outcomes(cancelledCtx, mismatchSrv.URL, mismatchSrv.URL, []string{"ord-0", "ord-1"}, 1)
	require.Error(t, err)

	// runB11 catches poison publish failure.
	storeB11Pub := newFakeDockyardStore()
	srB11PubErr, err := initSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/dockyard",
		NATSURL:    "nats://fake:4222",
		Publisher:  &defectiveFakePublisher{publishErr: fmt.Errorf("publish boom")},
		StartProcess: func(ctx context.Context, _ ProcessConfig) (ProcessHandle, error) {
			return startFakeReplica(ctx, storeB11Pub), nil
		},
		Scale: ScaleConfig{QuietWindow: 10 * time.Millisecond, PollInterval: 5 * time.Millisecond},
	})
	require.NoError(t, err)
	defer closeQuietly(srB11PubErr.cb)
	_, _, err = srB11PubErr.runB11(t.Context())
	require.ErrorContains(t, err, "publish boom")

	// runB12 catches second-replica start failure.
	var starts atomic.Int32
	srB12Rep2Fail, err := initSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/dockyard",
		NATSURL:    "nats://fake:4222",
		Publisher:  &fakePublisher{},
		StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
			if starts.Add(1) == 2 {
				return nil, fmt.Errorf("rep2 spawn boom")
			}
			return &staticHandle{baseURL: mismatchSrv.URL}, nil
		},
	})
	require.NoError(t, err)
	defer closeQuietly(srB12Rep2Fail.cb)
	// runB2, runB10, runB11, and runB12 catch second-replica start failure.
	for _, fn := range []func(context.Context) (string, int, error){
		srB12Rep2Fail.runB2,
		srB12Rep2Fail.runB10,
		srB12Rep2Fail.runB11,
		srB12Rep2Fail.runB12,
	} {
		starts.Store(0)
		_, _, err = fn(t.Context())
		require.ErrorContains(t, err, "rep2 spawn boom")
	}

	// NATSProxy handles unreachable upstream cleanly on dial by closing the client connection immediately.
	unreachableProxy, err := NewNATSProxy("nats://127.0.0.1:1")
	require.NoError(t, err)
	defer closeQuietly(unreachableProxy)
	c, err := net.DialTimeout("tcp", strings.TrimPrefix(unreachableProxy.URL(), "nats://"), time.Second)
	require.NoError(t, err)
	defer closeQuietly(c)
	requireNonTimeoutReadErr(t, c)
}

func requireNonTimeoutReadErr(t *testing.T, conn net.Conn) {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(time.Second)))
	buf := make([]byte, 1)
	_, err := conn.Read(buf)
	require.Error(t, err)
	if ne, ok := errors.AsType[net.Error](err); ok {
		require.Falsef(t, ne.Timeout(), "expected immediate close/reset, got read timeout: %v", err)
	}
}

func spec02DispatchWithBody(raw []byte) spec02.DispatchRecord {
	return spec02.DispatchRecord{RawBody: raw}
}
