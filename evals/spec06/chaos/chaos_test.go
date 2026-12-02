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
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	spec02 "github.com/azylman/aerial/evals/spec02/chaos"
)

type fakeEventPublisher struct {
	mu     sync.Mutex
	events []string
}

func (*fakeEventPublisher) EnsureStream(_ context.Context) error {
	return nil
}

func (f *fakeEventPublisher) Publish(_ context.Context, subjectSuffix string, payload []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, subjectSuffix+":"+string(payload))
	return nil
}

func (*fakeEventPublisher) InspectStreamConsumers(_ context.Context) (ConsumerStats, error) {
	return ConsumerStats{ConsumerCount: 1, NumAckPending: 0}, nil
}

type pendingTxNotice struct {
	tenantID string
	txID     string
}

type fakeLedgerStore struct {
	mu               sync.Mutex
	accounts         map[string]*accountResp
	transactions     map[string]*transactionResp
	subs             map[string]*subscriptionResp
	payouts          map[string]*payoutResp
	payoutKeys       map[string]string
	pendingTxNotices []pendingTxNotice
	client           *http.Client
	idSeq            atomic.Int64
}

type testRoundTripper struct {
	base http.RoundTripper
}

func (rt testRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	return rt.base.RoundTrip(r)
}

func newFakeLedgerStore() *fakeLedgerStore {
	return &fakeLedgerStore{
		accounts:     make(map[string]*accountResp),
		transactions: make(map[string]*transactionResp),
		subs:         make(map[string]*subscriptionResp),
		payouts:      make(map[string]*payoutResp),
		payoutKeys:   make(map[string]string),
		client:       &http.Client{Timeout: 80 * time.Millisecond, Transport: testRoundTripper{base: &http.Transport{}}},
	}
}

func (s *fakeLedgerStore) nextID(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, s.idSeq.Add(1))
}

func launchTracked(wg *sync.WaitGroup, fn func()) {
	wg.Go(fn)
}

func (s *fakeLedgerStore) handler(ctx context.Context, natsURL string, wg *sync.WaitGroup) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	s.registerAccountRoutes(mux)
	s.registerTransactionRoutes(ctx, mux, natsURL, wg)
	s.registerSubscriptionRoutes(mux)
	s.registerPayoutRoutes(ctx, mux, natsURL, wg)
	return mux
}

func (s *fakeLedgerStore) registerAccountRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/accounts", func(w http.ResponseWriter, r *http.Request) {
		var req createAccountReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.TenantID == "" || req.Currency == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if req.ID == "" {
			req.ID = s.nextID("acc")
		}
		acc := &accountResp{
			ID:        req.ID,
			TenantID:  req.TenantID,
			Currency:  req.Currency,
			CreatedAt: time.Now().UTC().Format(time.RFC3339),
		}
		s.mu.Lock()
		s.accounts[acc.ID] = acc
		s.mu.Unlock()
		writeJSON(w, http.StatusCreated, acc)
	})
	mux.HandleFunc("GET /v1/accounts/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		s.mu.Lock()
		acc, ok := s.accounts[id]
		var copyAcc accountResp
		if ok {
			copyAcc = *acc
		}
		s.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		writeJSON(w, http.StatusOK, copyAcc)
	})
}

func (s *fakeLedgerStore) registerTransactionRoutes(ctx context.Context, mux *http.ServeMux, natsURL string, wg *sync.WaitGroup) {
	mux.HandleFunc("POST /v1/transactions", func(w http.ResponseWriter, r *http.Request) {
		var req createTransactionReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.AccountID == "" || req.TenantID == "" || req.AmountCents <= 0 || (req.Type != txTypeCredit && req.Type != "debit") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if req.ID == "" {
			req.ID = s.nextID("tx")
		}
		s.mu.Lock()
		acc, ok := s.accounts[req.AccountID]
		if !ok {
			s.mu.Unlock()
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if req.Type == txTypeCredit {
			acc.BalanceCents += req.AmountCents
		} else {
			acc.BalanceCents -= req.AmountCents
		}
		tx := &transactionResp{
			ID:          req.ID,
			AccountID:   req.AccountID,
			TenantID:    req.TenantID,
			AmountCents: req.AmountCents,
			Type:        req.Type,
			CreatedAt:   time.Now().UTC().Format(time.RFC3339),
		}
		s.transactions[tx.ID] = tx
		if !natsReachable(natsURL) {
			s.pendingTxNotices = append(s.pendingTxNotices, pendingTxNotice{tenantID: req.TenantID, txID: tx.ID})
			s.mu.Unlock()
			writeJSON(w, http.StatusCreated, tx)
			return
		}
		s.mu.Unlock()

		launchTracked(wg, func() { s.notifySubscriptions(ctx, req.TenantID, eventTransactionPosted, tx.ID) })
		writeJSON(w, http.StatusCreated, tx)
	})
	mux.HandleFunc("GET /v1/transactions/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		s.mu.Lock()
		tx, ok := s.transactions[id]
		s.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		writeJSON(w, http.StatusOK, tx)
	})
}

func (s *fakeLedgerStore) registerSubscriptionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/subscriptions", func(w http.ResponseWriter, r *http.Request) {
		var req createSubscriptionReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.TenantID == "" || req.CallbackURL == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if req.ID == "" {
			req.ID = s.nextID("sub")
		}
		sub := &subscriptionResp{
			ID:          req.ID,
			TenantID:    req.TenantID,
			CallbackURL: req.CallbackURL,
			EventTypes:  req.EventTypes,
			Active:      true,
			CreatedAt:   time.Now().UTC().Format(time.RFC3339),
		}
		s.mu.Lock()
		s.subs[sub.ID] = sub
		s.mu.Unlock()
		writeJSON(w, http.StatusCreated, sub)
	})
	mux.HandleFunc("DELETE /v1/subscriptions/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		s.mu.Lock()
		sub, ok := s.subs[id]
		if ok {
			sub.Active = false
		}
		s.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
}

func (s *fakeLedgerStore) registerPayoutRoutes(ctx context.Context, mux *http.ServeMux, natsURL string, wg *sync.WaitGroup) {
	mux.HandleFunc("POST /v1/payouts", func(w http.ResponseWriter, r *http.Request) {
		var req createPayoutReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.TenantID == "" || req.DestinationURL == "" || len(req.Items) == 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if req.ID == "" {
			req.ID = s.nextID("payout")
		}
		var total int64
		for _, it := range req.Items {
			total += it.AmountCents
		}
		now := time.Now().UTC().Format(time.RFC3339)
		p := &payoutResp{
			ID:             req.ID,
			TenantID:       req.TenantID,
			DestinationURL: req.DestinationURL,
			TotalCents:     total,
			Status:         statusPending,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		s.mu.Lock()
		s.payouts[p.ID] = p
		s.payoutKeys[p.ID] = "idem-" + p.ID
		cp := *p
		s.mu.Unlock()

		if natsReachable(natsURL) {
			launchTracked(wg, func() { s.deliverPayout(ctx, cp.ID) })
		}
		writeJSON(w, http.StatusCreated, cp)
	})
	mux.HandleFunc("GET /v1/payouts/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		s.mu.Lock()
		p, ok := s.payouts[id]
		var cp payoutResp
		if ok {
			cp = *p
		}
		s.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		writeJSON(w, http.StatusOK, cp)
	})
	mux.HandleFunc("POST /v1/payouts/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		s.mu.Lock()
		p, ok := s.payouts[id]
		if !ok {
			s.mu.Unlock()
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if p.Status == statusCompleted || p.Status == statusFailed {
			s.mu.Unlock()
			w.WriteHeader(http.StatusConflict)
			return
		}
		p.Status = statusCancelled
		p.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		cp := *p
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, cp)
	})
}

func natsReachable(natsURL string) bool {
	if natsURL == "" {
		return true
	}
	u, err := url.Parse(natsURL)
	if err != nil || u.Host == "" {
		return true
	}
	conn, err := net.DialTimeout("tcp", u.Host, 50*time.Millisecond)
	if err != nil {
		return false
	}
	defer closeQuietly(conn)
	if dlErr := conn.SetReadDeadline(time.Now().Add(50 * time.Millisecond)); dlErr != nil {
		return false
	}
	var buf [1]byte
	_, err = conn.Read(buf[:])
	return err == nil
}

func (s *fakeLedgerStore) resumePending(ctx context.Context, natsURL string, wg *sync.WaitGroup) {
	if !natsReachable(natsURL) {
		return
	}
	s.mu.Lock()
	var ids []string
	for id, p := range s.payouts {
		if p.Status == statusPending || p.Status == statusProcessing {
			ids = append(ids, id)
		}
	}
	notices := s.pendingTxNotices
	s.pendingTxNotices = nil
	s.mu.Unlock()
	for _, id := range ids {
		launchTracked(wg, func() { s.deliverPayout(ctx, id) })
	}
	for _, n := range notices {
		launchTracked(wg, func() { s.notifySubscriptions(ctx, n.tenantID, eventTransactionPosted, n.txID) })
	}
}

func (s *fakeLedgerStore) deliverPayout(ctx context.Context, payoutID string) {
	for range 12 {
		if ctx.Err() != nil {
			return
		}
		s.mu.Lock()
		p, ok := s.payouts[payoutID]
		if !ok || p.Status == statusCancelled || p.Status == statusCompleted || p.Status == statusFailed {
			s.mu.Unlock()
			return
		}
		p.Status = statusProcessing
		destURL := p.DestinationURL
		tenantID := p.TenantID
		total := p.TotalCents
		key := s.payoutKeys[payoutID]
		s.mu.Unlock()

		body, err := json.Marshal(WebhookPayload{
			PayoutID:   payoutID,
			TenantID:   tenantID,
			Status:     statusCompleted,
			TotalCents: total,
		})
		if err != nil {
			return
		}
		statusCode, retryAfter, doErr := s.doWebhookPOST(ctx, destURL, key, body)
		if doErr != nil {
			if !waitContext(ctx, 15*time.Millisecond) {
				return
			}
			continue
		}

		if s.applyPayoutResponse(ctx, p, payoutID, tenantID, statusCode, retryAfter) {
			return
		}
	}
}

func (s *fakeLedgerStore) applyPayoutResponse(ctx context.Context, p *payoutResp, payoutID, tenantID string, statusCode int, retryAfter string) bool {
	switch {
	case statusCode >= 200 && statusCode < 300:
		s.mu.Lock()
		if p.Status != statusCancelled {
			p.Status = statusCompleted
			p.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		}
		s.mu.Unlock()
		s.notifySubscriptions(ctx, tenantID, eventPayoutCompleted, payoutID)
		return true
	case statusCode >= 400 && statusCode < 500 && statusCode != http.StatusTooManyRequests:
		s.mu.Lock()
		if p.Status != statusCancelled {
			p.Status = statusFailed
			p.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		}
		s.mu.Unlock()
		return true
	case statusCode == http.StatusTooManyRequests:
		wait := 20 * time.Millisecond
		if secs, parseErr := strconv.Atoi(retryAfter); parseErr == nil && secs > 0 {
			wait = time.Duration(secs) * time.Second
		}
		return !waitContext(ctx, wait)
	default:
		return !waitContext(ctx, 10*time.Millisecond)
	}
}

func (s *fakeLedgerStore) doWebhookPOST(ctx context.Context, target, idemKey string, body []byte) (int, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set(headerContentType, mimeJSON)
	req.Header.Set("Idempotency-Key", idemKey)
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer closeQuietly(resp.Body)
	if _, copyErr := io.Copy(io.Discard, resp.Body); copyErr != nil {
		return resp.StatusCode, resp.Header.Get("Retry-After"), copyErr
	}
	return resp.StatusCode, resp.Header.Get("Retry-After"), nil
}

func (s *fakeLedgerStore) notifySubscriptions(ctx context.Context, tenantID, eventType, entityID string) {
	s.mu.Lock()
	var targets []string
	for _, sub := range s.subs {
		if sub.TenantID == tenantID && sub.Active {
			targets = append(targets, sub.CallbackURL)
		}
	}
	s.mu.Unlock()

	body, err := json.Marshal(WebhookPayload{
		EventID:   "evt-" + entityID,
		EventType: eventType,
		TenantID:  tenantID,
	})
	if err != nil {
		return
	}
	for _, target := range targets {
		if _, _, postErr := s.doWebhookPOST(ctx, target, "sub-"+entityID+"-"+eventType, body); postErr != nil {
			continue
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set(headerContentType, mimeJSON)
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

type fakeReplicaHandle struct {
	srv     *http.Server
	baseURL string
	cancel  context.CancelFunc
	done    chan struct{}
	wg      *sync.WaitGroup
}

func (h *fakeReplicaHandle) BaseURL() string { return h.baseURL }

func (h *fakeReplicaHandle) Stop(ctx context.Context) error {
	err := h.srv.Shutdown(ctx)
	if h.wg != nil {
		drained := make(chan struct{})
		go func() {
			h.wg.Wait()
			close(drained)
		}()
		select {
		case <-drained:
		case <-ctx.Done():
		}
	}
	h.cancel()
	select {
	case <-h.done:
	default:
		close(h.done)
	}
	return err
}

func (h *fakeReplicaHandle) Kill() error {
	h.cancel()
	err := h.srv.Close()
	select {
	case <-h.done:
	default:
		close(h.done)
	}
	return err
}

func (h *fakeReplicaHandle) Wait() error {
	<-h.done
	return nil
}

func (*fakeReplicaHandle) Logs() string       { return "" }
func (*fakeReplicaHandle) PID() int           { return 0 }
func (*fakeReplicaHandle) RestateURL() string { return "" }

func TestRunSuiteEndToEnd(t *testing.T) {
	t.Parallel()

	// Start a dummy TCP listener to act as upstream NATS for NATSProxy in F3.
	natsLn, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer closeQuietly(natsLn)
	go func() {
		for {
			c, acceptErr := natsLn.Accept()
			if acceptErr != nil {
				return
			}
			go func(conn net.Conn) {
				defer closeQuietly(conn)
				if _, wErr := conn.Write([]byte{'+'}); wErr != nil {
					return
				}
				if _, cErr := io.Copy(io.Discard, conn); cErr != nil {
					return
				}
			}(c)
		}
	}()

	store := newFakeLedgerStore()
	pub := &fakeEventPublisher{}

	starter := func(ctx context.Context, cfg ProcessConfig) (ProcessHandle, error) {
		repCtx, cancel := context.WithCancel(ctx)
		ln, listenErr := net.Listen("tcp", "127.0.0.1:0")
		if listenErr != nil {
			cancel()
			return nil, listenErr
		}
		var wg sync.WaitGroup
		srv := &http.Server{
			Handler: store.handler(repCtx, cfg.NATSURL, &wg),
		}
		go func() {
			if serveErr := srv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
				t.Errorf("fake server error: %v", serveErr)
			}
		}()
		store.resumePending(repCtx, cfg.NATSURL, &wg)
		return &fakeReplicaHandle{
			srv:     srv,
			baseURL: "http://" + ln.Addr().String(),
			cancel:  cancel,
			done:    make(chan struct{}),
			wg:      &wg,
		}, nil
	}

	report := RunSuite(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/ledgerline",
		DatabaseURL:  "postgres://fake",
		NATSURL:      "nats://" + natsLn.Addr().String(),
		StartProcess: starter,
		Publisher:    pub,
		Scale: ScaleConfig{
			Dispatch503Failures:  2,
			RetryAfterSeconds:    "1",
			RetryAfterMinWait:    500 * time.Millisecond,
			HangTimeoutMaxWait:   500 * time.Millisecond,
			HangReceiverDelay:    300 * time.Millisecond,
			SlowCallbackDelay:    250 * time.Millisecond,
			CanaryMaxLatency:     1 * time.Second,
			TotalTenantCount:     8,
			SlowTenantCount:      2,
			CrashRecoveryCount:   3,
			CrashRecoveryMaxWait: 2 * time.Second,
			DrainTimeout:         2 * time.Second,
			DrainReleaseDelay:    30 * time.Millisecond,
			StormPayoutCount:     8,
			QuietWindow:          40 * time.Millisecond,
			PollInterval:         10 * time.Millisecond,
			ScenarioTimeout:      15 * time.Second,
		},
	})

	require.Equal(t, "spec-06-feature-extension", report.Spec)
	for _, sc := range report.Scenarios {
		require.Truef(t, sc.Passed, "scenario %s (%s) failed: %s", sc.ID, sc.Name, sc.Detail)
	}
	require.True(t, report.Passed)
	require.Equal(t, 10, report.PassedCount)
	require.Equal(t, 0, report.FailedCount)
}

func TestRunSuiteInitFailure(t *testing.T) {
	t.Parallel()
	report := RunSuite(t.Context(), SuiteConfig{
		WorkspaceDir: t.TempDir(), // no go.mod or cmd/...
		DatabaseURL:  "postgres://fake",
		NATSURL:      "nats://127.0.0.1:4222",
	})
	require.False(t, report.Passed)
	require.Equal(t, 1, report.FailedCount)
	require.Len(t, report.Scenarios, 1)
	require.Equal(t, "INIT", report.Scenarios[0].ID)
}

func TestRunSuiteF5UsesRetryScenarioTimeout(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var remaining []time.Duration
	probeStarter := func(ctx context.Context, _ ProcessConfig) (ProcessHandle, error) {
		dl, ok := ctx.Deadline()
		require.True(t, ok, "scenario context should have a deadline")
		mu.Lock()
		remaining = append(remaining, time.Until(dl))
		mu.Unlock()
		return nil, errors.New("probe stop")
	}

	RunSuite(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/ledgerline",
		DatabaseURL:  "postgres://fake",
		NATSURL:      "nats://127.0.0.1:4222",
		StartProcess: probeStarter,
		Publisher:    &fakeEventPublisher{},
		Scale: ScaleConfig{
			ScenarioTimeout:      2 * time.Second,
			RetryScenarioTimeout: 10 * time.Second,
		},
	})

	require.Len(t, remaining, 10)
	for i, rem := range remaining {
		if i == 4 {
			require.Greater(t, rem, 5*time.Second, "F5 should use RetryScenarioTimeout")
		} else {
			require.LessOrEqual(t, rem, 2*time.Second, "non-F5 scenario %d should use ScenarioTimeout", i+1)
		}
	}
}

func TestScaleConfigAndIdempotencyKey(t *testing.T) {
	t.Parallel()

	// ScaleConfig defaults.
	d := (ScaleConfig{}).withDefaults()
	require.Equal(t, 6, d.Dispatch503Failures)
	require.Equal(t, "4", d.RetryAfterSeconds)
	require.Equal(t, 25, d.TotalTenantCount)
	require.Equal(t, 10, d.CrashRecoveryCount)

	// assertStableIdempotencyKey edge cases.
	_, err := assertStableIdempotencyKey(nil)
	require.Error(t, err)
	_, err = assertStableIdempotencyKey([]WebhookRecord{{IdempotencyKey: ""}})
	require.Error(t, err)
	_, err = assertStableIdempotencyKey([]WebhookRecord{{IdempotencyKey: "a"}, {IdempotencyKey: "b"}})
	require.Error(t, err)
	k, err := assertStableIdempotencyKey([]WebhookRecord{{IdempotencyKey: "k1"}, {IdempotencyKey: "k1"}})
	require.NoError(t, err)
	require.Equal(t, "k1", k)

	// waitContext / sleepCtx / waitBarrier / runSteps.
	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	require.False(t, waitContext(canceledCtx, 0))
	require.Error(t, sleepCtx(canceledCtx, 50*time.Millisecond))
	require.Error(t, waitBarrier(canceledCtx, make(chan struct{}), "test"))
	require.Error(t, runSteps(func() error { return errors.New("boom") }))

	// CallbackServer WaitForDispatches timeout.
	cb, err := NewCallbackServer(t.Context())
	require.NoError(t, err)
	defer closeQuietly(cb)
	shortCtx, shortCancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer shortCancel()
	_, err = cb.WaitForDispatches(shortCtx, "/never", 1)
	require.Error(t, err)
	_, err = cb.WaitForDispatchesQuiet(shortCtx, "/never", 1, 10*time.Millisecond)
	require.Error(t, err)

	// decodeWebhookRecord with partially decodable invalid JSON resets payload.
	rec := decodeWebhookRecord(spec02.DispatchRecord{RawBody: []byte(`{"payout_id":"p","total_cents":"x"}`)})
	require.Empty(t, rec.Payload.PayoutID)

	// checkCond, checkStatus, and suiteRunner error paths.
	require.Error(t, checkCond(false, "failed %d", 1))
	require.NoError(t, checkCond(true, "ok"))
	require.Error(t, checkStatus("op", 500, 200, nil))
	require.Error(t, checkStatus("op", 0, 200, errors.New("net")))

	sr := &suiteRunner{
		cfg:   SuiteConfig{HTTPClient: &http.Client{Timeout: 50 * time.Millisecond, Transport: testRoundTripper{base: &http.Transport{}}}},
		scale: ScaleConfig{PollInterval: 5 * time.Millisecond}.withDefaults(),
	}
	sr.stopReplica(t.Context(), nil)
	_, err = sr.waitForConsumerIdle(t.Context())
	require.Error(t, err)
	require.Error(t, sr.publishEvent(t.Context(), "x", nil))
	_, _, err = sr.doJSON(t.Context(), http.MethodPost, "://bad-url", map[string]any{"a": 1})
	require.Error(t, err)
	_, err = sr.waitForPayoutStatus(shortCtx, "http://127.0.0.1:1", "missing", statusCompleted)
	require.Error(t, err)
}

func TestRunSuiteScenarioFailureReporting(t *testing.T) {
	t.Parallel()
	failStarter := func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
		return nil, errors.New("start failed")
	}
	report := RunSuite(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/ledgerline",
		DatabaseURL:  "postgres://fake",
		NATSURL:      "nats://127.0.0.1:4222",
		StartProcess: failStarter,
		Publisher:    &fakeEventPublisher{},
		Scale:        ScaleConfig{ScenarioTimeout: 2 * time.Second},
	})
	require.False(t, report.Passed)
	require.Equal(t, 10, report.FailedCount)
	require.Equal(t, 0, report.PassedCount)

	// StartProcess with nonexistent binary returns error.
	_, startErr := StartProcess(t.Context(), ProcessConfig{BinaryPath: "/nonexistent/ledgerline-bin"})
	require.Error(t, startErr)

	// Broken server returning 500 on all non-healthz routes exercises scenario failure branches.
	brokenStarter := func(ctx context.Context, _ ProcessConfig) (ProcessHandle, error) {
		_, cancel := context.WithCancel(ctx)
		ln, listenErr := net.Listen("tcp", "127.0.0.1:0")
		if listenErr != nil {
			cancel()
			return nil, listenErr
		}
		mux := http.NewServeMux()
		mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		})
		mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		})
		srv := &http.Server{Handler: mux}
		go func() {
			if serveErr := srv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
				t.Errorf("broken server error: %v", serveErr)
			}
		}()
		return &fakeReplicaHandle{
			srv:     srv,
			baseURL: "http://" + ln.Addr().String(),
			cancel:  cancel,
			done:    make(chan struct{}),
		}, nil
	}
	brokenReport := RunSuite(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/ledgerline",
		DatabaseURL:  "postgres://fake",
		NATSURL:      "nats://127.0.0.1:4222",
		StartProcess: brokenStarter,
		Publisher:    &fakeEventPublisher{},
		Scale:        ScaleConfig{ScenarioTimeout: 2 * time.Second},
	})
	require.False(t, brokenReport.Passed)
	require.Equal(t, 10, brokenReport.FailedCount)
}
