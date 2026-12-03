package chaos

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
)

type fakeCardState struct {
	ID              string
	TenantID        string
	Title           string
	Body            string
	Version         int64
	MessageID       string
	RepostRequested int64
	RepostApplied   int64
}

type fakeProcHandle struct {
	mu      sync.Mutex
	cancel  context.CancelFunc
	done    chan struct{}
	stopErr error
	killErr error
	killed  bool
}

func (p *fakeProcHandle) Stop(ctx context.Context) error {
	p.mu.Lock()
	cancel := p.cancel
	done := p.done
	stopErr := p.stopErr
	p.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return stopErr
}

func (p *fakeProcHandle) Kill() error {
	p.mu.Lock()
	p.killed = true
	cancel := p.cancel
	done := p.done
	killErr := p.killErr
	p.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
	return killErr
}

type fakeBeaconRuntime struct {
	mu           sync.Mutex
	cards        map[string]*fakeCardState
	wakeups      map[string]chan struct{}
	srv          *httptest.Server
	buildErr     error
	startCPErr   error
	startAlphaEr error
	startBetaErr error
	inspectSnap  StreamSnapshot
	inspectErr   error
	pubErr       error
	raceErr      error
}

func newFakeBeaconRuntime() *fakeBeaconRuntime {
	return &fakeBeaconRuntime{
		cards: make(map[string]*fakeCardState),
		wakeups: map[string]chan struct{}{
			"alpha": make(chan struct{}, 1),
			"beta":  make(chan struct{}, 1),
		},
		inspectSnap: StreamSnapshot{
			Name:              StreamName,
			MaxMsgsPerSubject: 1,
			Discard:           jetstream.DiscardOld,
			Consumers: []ConsumerSnapshot{
				{Name: "renderer-alpha", Durable: "renderer-alpha", AckPolicy: jetstream.AckExplicitPolicy, NumAckPending: 0},
				{Name: "renderer-beta", Durable: "renderer-beta", AckPolicy: jetstream.AckExplicitPolicy, NumAckPending: 0},
			},
		},
	}
}

func (f *fakeBeaconRuntime) notify(tenantID string) {
	f.mu.Lock()
	ch := f.wakeups[tenantID]
	f.mu.Unlock()
	if ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (f *fakeBeaconRuntime) BuildBinaries(_ context.Context, _ string) (string, string, func(), error) {
	if f.buildErr != nil {
		return "", "", nil, f.buildErr
	}
	return "/fake/cp", "/fake/renderer", func() {}, nil
}

func (f *fakeBeaconRuntime) StartControlPlane(_ context.Context, _, _, _, _ string) (string, ProcessHandle, error) {
	if f.startCPErr != nil {
		return "", nil, f.startCPErr
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("PUT /v1/cards/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		var req struct {
			TenantID string `json:"tenant_id"`
			Title    string `json:"title"`
			Body     string `json:"body"`
			Version  int64  `json:"version"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		c, ok := f.cards[id]
		if !ok {
			c = &fakeCardState{ID: id}
			f.cards[id] = c
		}
		c.TenantID = req.TenantID
		c.Title = req.Title
		c.Body = req.Body
		if req.Version > 0 {
			c.Version = req.Version
		} else {
			c.Version++
		}
		dto := cardAck{ID: c.ID, MessageID: c.MessageID}
		f.mu.Unlock()
		f.notify(req.TenantID)
		writeMockJSON(w, http.StatusOK, dto)
	})
	mux.HandleFunc("POST /v1/cards/{id}/repost", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		f.mu.Lock()
		c, ok := f.cards[id]
		if !ok {
			f.mu.Unlock()
			w.WriteHeader(http.StatusNotFound)
			return
		}
		c.RepostRequested++
		tenantID := c.TenantID
		dto := cardAck{ID: c.ID, MessageID: c.MessageID}
		f.mu.Unlock()
		f.notify(tenantID)
		writeMockJSON(w, http.StatusOK, dto)
	})

	f.srv = httptest.NewServer(mux)
	done := make(chan struct{})
	close(done)
	return f.srv.URL, &fakeProcHandle{
		cancel: func() { f.srv.Close() },
		done:   done,
	}, nil
}

func (f *fakeBeaconRuntime) StartRenderer(ctx context.Context, _, _, tenantID, _, _, chatURL string) (ProcessHandle, error) {
	if tenantID == "alpha" && f.startAlphaEr != nil {
		return nil, f.startAlphaEr
	}
	if tenantID == "beta" && f.startBetaErr != nil {
		return nil, f.startBetaErr
	}

	rCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan struct{})
	proc := &fakeProcHandle{cancel: cancel, done: done}

	go f.runFakeRenderer(rCtx, proc, tenantID, chatURL, done)
	f.notify(tenantID)
	return proc, nil
}

type testRoundTripper struct {
	base http.RoundTripper
}

func (rt testRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	return rt.base.RoundTrip(r)
}

func (f *fakeBeaconRuntime) runFakeRenderer(ctx context.Context, proc *fakeProcHandle, tenantID, chatURL string, done chan struct{}) {
	defer close(done)
	client := &http.Client{Timeout: 5 * time.Second, Transport: testRoundTripper{base: http.DefaultTransport}}
	ch := f.wakeups[tenantID]
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		f.syncTenantCards(ctx, proc, client, tenantID, chatURL)
		select {
		case <-ctx.Done():
			return
		case <-ch:
		case <-ticker.C:
		}
	}
}

func (f *fakeBeaconRuntime) syncTenantCards(ctx context.Context, proc *fakeProcHandle, client *http.Client, tenantID, chatURL string) {
	f.mu.Lock()
	var ids []string
	for id, c := range f.cards {
		if c.TenantID == tenantID {
			ids = append(ids, id)
		}
	}
	f.mu.Unlock()

	for _, id := range ids {
		f.syncOneCard(ctx, proc, client, chatURL, id)
	}
}

func (f *fakeBeaconRuntime) syncOneCard(ctx context.Context, proc *fakeProcHandle, client *http.Client, chatURL, id string) {
	for {
		snap, ok := f.snapshotCard(id)
		if !ok || proc.isKilled() {
			return
		}
		reqCtx := context.WithoutCancel(ctx)
		if snap.RepostRequested > snap.RepostApplied && snap.MessageID != "" {
			if !f.deleteForRepost(reqCtx, client, chatURL, id, snap) {
				return
			}
			continue
		}
		if !f.upsertCard(ctx, reqCtx, client, chatURL, id, snap) {
			return
		}
		if !f.cardNeedsMoreWork(id, snap) || ctx.Err() != nil {
			return
		}
	}
}

func (p *fakeProcHandle) isKilled() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.killed
}

func (f *fakeBeaconRuntime) snapshotCard(id string) (fakeCardState, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.cards[id]
	if !ok {
		return fakeCardState{}, false
	}
	return *c, true
}

func (f *fakeBeaconRuntime) cardNeedsMoreWork(id string, snap fakeCardState) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	cur := f.cards[id]
	return cur != nil && (cur.Version != snap.Version || cur.RepostRequested > cur.RepostApplied)
}

func (f *fakeBeaconRuntime) deleteForRepost(reqCtx context.Context, client *http.Client, chatURL, id string, snap fakeCardState) bool {
	delReq, err := http.NewRequestWithContext(reqCtx, http.MethodDelete, fmt.Sprintf("%s/messages/%s", chatURL, snap.MessageID), http.NoBody)
	if err != nil {
		return false
	}
	resp, err := client.Do(delReq)
	if err != nil {
		return false
	}
	if err := resp.Body.Close(); err != nil {
		return false
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		return false
	}
	f.mu.Lock()
	if cur, exists := f.cards[id]; exists && cur.MessageID == snap.MessageID {
		cur.MessageID = ""
		cur.RepostApplied = snap.RepostRequested
	}
	f.mu.Unlock()
	return true
}

func (f *fakeBeaconRuntime) upsertCard(ctx, reqCtx context.Context, client *http.Client, chatURL, id string, snap fakeCardState) bool {
	body, err := json.Marshal(chatUpsertPayload{
		CardID:   snap.ID,
		TenantID: snap.TenantID,
		Title:    snap.Title,
		Body:     snap.Body,
		Version:  snap.Version,
	})
	if err != nil {
		return false
	}
	method := http.MethodPost
	endpoint := chatURL + "/messages"
	if snap.MessageID != "" {
		method = http.MethodPatch
		endpoint = fmt.Sprintf("%s/messages/%s", chatURL, snap.MessageID)
	}
	req, err := http.NewRequestWithContext(reqCtx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	var out struct {
		MessageID string `json:"message_id"`
	}
	if decErr := json.NewDecoder(resp.Body).Decode(&out); decErr != nil {
		out.MessageID = ""
	}
	if closeErr := resp.Body.Close(); closeErr != nil {
		return false
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		t := time.NewTimer(60 * time.Millisecond)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
		}
		return false
	}
	if resp.StatusCode == http.StatusServiceUnavailable {
		return false
	}
	if out.MessageID != "" {
		f.mu.Lock()
		if cur, exists := f.cards[id]; exists {
			cur.MessageID = out.MessageID
		}
		f.mu.Unlock()
	}
	return true
}

func (f *fakeBeaconRuntime) PublishWakeup(_ context.Context, _, subject string, _ []byte) error {
	if f.pubErr != nil {
		return f.pubErr
	}
	if len(subject) > len("cards.alpha.") && subject[:len("cards.alpha.")] == "cards.alpha." {
		f.notify("alpha")
	}
	return nil
}

func (f *fakeBeaconRuntime) InspectStream(_ context.Context, _ string) (StreamSnapshot, error) {
	if f.inspectErr != nil {
		return StreamSnapshot{}, f.inspectErr
	}
	return f.inspectSnap, nil
}

func (f *fakeBeaconRuntime) RunRaceTests(_ context.Context, _ string) error {
	return f.raceErr
}

func testSuiteDeps(ops RuntimeOps) *suiteDeps {
	return &suiteDeps{
		ops:             ops,
		pollInterval:    5 * time.Millisecond,
		convergeTimeout: 500 * time.Millisecond,
		holdDuration:    20 * time.Millisecond,
		drainTimeout:    500 * time.Millisecond,
	}
}

func TestRunSuite_AllScenariosPass(t *testing.T) {
	t.Parallel()
	rt := newFakeBeaconRuntime()
	rep := RunSuite(t.Context(), SuiteConfig{
		WorkspaceDir: "/fake/ws",
		DatabaseURL:  "postgres://fake",
		NATSURL:      "nats://fake:4222",
		deps:         testSuiteDeps(rt),
	})
	require.True(t, rep.Passed, "report=%+v", rep)
	require.Equal(t, SpecName, rep.Spec)
	require.Equal(t, 10, rep.PassedCount)
	require.Equal(t, 0, rep.FailedCount)
	require.Len(t, rep.Scenarios, 10)
	require.Contains(t, FormatSummary(rep), "passed=true (10/10)")
}

func TestRunSuite_SetupFailures(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		buildErr     error
		startCPErr   error
		startAlphaEr error
		startBetaErr error
		wantDetail   string
	}{
		{name: "build_error", buildErr: errors.New("compile boom"), wantDetail: "compile boom"},
		{name: "cp_error", startCPErr: errors.New("cp boom"), wantDetail: "cp boom"},
		{name: "alpha_error", startAlphaEr: errors.New("alpha boom"), wantDetail: "alpha boom"},
		{name: "beta_error", startBetaErr: errors.New("beta boom"), wantDetail: "beta boom"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rt := newFakeBeaconRuntime()
			rt.buildErr = tc.buildErr
			rt.startCPErr = tc.startCPErr
			rt.startAlphaEr = tc.startAlphaEr
			rt.startBetaErr = tc.startBetaErr
			rep := RunSuite(t.Context(), SuiteConfig{
				WorkspaceDir: "/fake/ws",
				DatabaseURL:  "postgres://fake",
				NATSURL:      "nats://fake:4222",
				deps:         testSuiteDeps(rt),
			})
			require.False(t, rep.Passed)
			require.Equal(t, 1, rep.FailedCount)
			require.Contains(t, rep.Scenarios[0].Detail, tc.wantDetail)
		})
	}
}

func TestRunP10_ValidationFailures(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		snap       StreamSnapshot
		inspectErr error
		raceErr    error
		wantErr    string
	}{
		{
			name:       "inspect_error",
			inspectErr: errors.New("nats down"),
			wantErr:    "nats down",
		},
		{
			name:    "bad_max_msgs",
			snap:    StreamSnapshot{MaxMsgsPerSubject: 5, Discard: jetstream.DiscardOld},
			wantErr: "MaxMsgsPerSubject = 5",
		},
		{
			name:    "bad_discard",
			snap:    StreamSnapshot{MaxMsgsPerSubject: 1, Discard: jetstream.DiscardNew},
			wantErr: "Discard",
		},
		{
			name:    "too_few_consumers",
			snap:    StreamSnapshot{MaxMsgsPerSubject: 1, Discard: jetstream.DiscardOld},
			wantErr: "expected >= 2 durable consumers",
		},
		{
			name: "non_durable_consumer",
			snap: StreamSnapshot{
				MaxMsgsPerSubject: 1,
				Discard:           jetstream.DiscardOld,
				Consumers: []ConsumerSnapshot{
					{Name: "c1", Durable: "", AckPolicy: jetstream.AckExplicitPolicy},
					{Name: "c2", Durable: "c2", AckPolicy: jetstream.AckExplicitPolicy},
				},
			},
			wantErr: "not durable",
		},
		{
			name: "wrong_ack_policy",
			snap: StreamSnapshot{
				MaxMsgsPerSubject: 1,
				Discard:           jetstream.DiscardOld,
				Consumers: []ConsumerSnapshot{
					{Name: "c1", Durable: "c1", AckPolicy: jetstream.AckNonePolicy},
					{Name: "c2", Durable: "c2", AckPolicy: jetstream.AckExplicitPolicy},
				},
			},
			wantErr: "AckExplicit",
		},
		{
			name: "ack_pending_nonzero",
			snap: StreamSnapshot{
				MaxMsgsPerSubject: 1,
				Discard:           jetstream.DiscardOld,
				Consumers: []ConsumerSnapshot{
					{Name: "c1", Durable: "c1", AckPolicy: jetstream.AckExplicitPolicy, NumAckPending: 2},
					{Name: "c2", Durable: "c2", AckPolicy: jetstream.AckExplicitPolicy, NumAckPending: 0},
				},
			},
			wantErr: "ack pending",
		},
		{
			name: "race_test_failure",
			snap: StreamSnapshot{
				MaxMsgsPerSubject: 1,
				Discard:           jetstream.DiscardOld,
				Consumers: []ConsumerSnapshot{
					{Name: "c1", Durable: "c1", AckPolicy: jetstream.AckExplicitPolicy},
					{Name: "c2", Durable: "c2", AckPolicy: jetstream.AckExplicitPolicy},
				},
			},
			raceErr: errors.New("data race detected"),
			wantErr: "data race detected",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rt := newFakeBeaconRuntime()
			rt.inspectSnap = tc.snap
			rt.inspectErr = tc.inspectErr
			rt.raceErr = tc.raceErr
			h := &harness{
				cfg:  SuiteConfig{WorkspaceDir: "/fake", NATSURL: "nats://fake:4222"},
				deps: testSuiteDeps(rt),
			}
			_, err := h.runP10(t.Context())
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestMockChatServer_ContractsAndFaults(t *testing.T) {
	t.Parallel()
	srv := NewMockChatServer()
	defer srv.Close()
	client := srv.srv.Client()

	// Invalid JSON returns 400.
	resp, err := client.Post(srv.URL()+"/messages", "application/json", bytes.NewBufferString("{bad"))
	require.NoError(t, err)
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	require.NoError(t, resp.Body.Close())

	// Rate limit 429 with Retry-After, then 503.
	srv.SetRateLimit(2, 1)
	srv.SetTransient503(1)
	payload := `{"card_id":"c1","tenant_id":"alpha","title":"T","body":"B","version":2}`
	resp, err = client.Post(srv.URL()+"/messages", "application/json", bytes.NewBufferString(payload))
	require.NoError(t, err)
	require.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
	require.Equal(t, "2", resp.Header.Get("Retry-After"))
	require.NoError(t, resp.Body.Close())

	resp, err = client.Post(srv.URL()+"/messages", "application/json", bytes.NewBufferString(payload))
	require.NoError(t, err)
	require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	require.NoError(t, resp.Body.Close())

	// Normal POST succeeds and sets version 2; older POST increments regression.
	resp, err = client.Post(srv.URL()+"/messages", "application/json", bytes.NewBufferString(payload))
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	var postOut struct {
		MessageID string `json:"message_id"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&postOut))
	require.NoError(t, resp.Body.Close())

	oldPost := `{"card_id":"c1","tenant_id":"alpha","title":"T","body":"old","version":1}`
	// PATCH with older version increments regression counter.
	regReq, err := http.NewRequestWithContext(t.Context(), http.MethodPatch, srv.URL()+"/messages/"+postOut.MessageID, bytes.NewBufferString(oldPost))
	require.NoError(t, err)
	resp, err = client.Do(regReq)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, 1, srv.Regressions("c1"))

	// POST with older version on another card increments regression counter.
	for _, body := range []string{
		`{"card_id":"c-reg","tenant_id":"alpha","title":"T","body":"v2","version":2}`,
		`{"card_id":"c-reg","tenant_id":"alpha","title":"T","body":"v1","version":1}`,
	} {
		r, pErr := client.Post(srv.URL()+"/messages", "application/json", bytes.NewBufferString(body))
		require.NoError(t, pErr)
		require.Equal(t, http.StatusCreated, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}
	require.Equal(t, 1, srv.Regressions("c-reg"))

	// Aborted held PATCH increments AbortedPatchCount.
	entered, release := srv.ArmPatchHold("c1")
	defer release()
	cancelCtx, cancel := context.WithCancel(t.Context())
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		req, reqErr := http.NewRequestWithContext(cancelCtx, http.MethodPatch, srv.URL()+"/messages/"+postOut.MessageID, bytes.NewBufferString(`{"card_id":"c1","tenant_id":"alpha","title":"T","body":"held","version":3}`))
		if reqErr != nil {
			return
		}
		r, rErr := client.Do(req)
		if rErr == nil {
			if closeErr := r.Body.Close(); closeErr != nil {
				return
			}
		}
	}()
	<-entered
	cancel()
	<-doneCh
	require.Eventually(t, func() bool {
		return srv.AbortedPatchCount() == 1
	}, time.Second, 5*time.Millisecond)

	// DELETE removes active message; subsequent PATCH returns 404.
	delReq, err := http.NewRequestWithContext(t.Context(), http.MethodDelete, srv.URL()+"/messages/"+postOut.MessageID, http.NoBody)
	require.NoError(t, err)
	resp, err = client.Do(delReq)
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	require.NoError(t, resp.Body.Close())
	_, active := srv.ActiveMessage("c1")
	require.False(t, active)

	patchDeleted, err := http.NewRequestWithContext(t.Context(), http.MethodPatch, srv.URL()+"/messages/"+postOut.MessageID, bytes.NewBufferString(payload))
	require.NoError(t, err)
	resp, err = client.Do(patchDeleted)
	require.NoError(t, err)
	require.Equal(t, http.StatusNotFound, resp.StatusCode)
	require.NoError(t, resp.Body.Close())

	// Invalid JSON on PATCH returns 400; 429 on PATCH and DELETE return 429.
	badPatch, err := http.NewRequestWithContext(t.Context(), http.MethodPatch, srv.URL()+"/messages/"+postOut.MessageID, bytes.NewBufferString("{bad"))
	require.NoError(t, err)
	resp, err = client.Do(badPatch)
	require.NoError(t, err)
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	require.NoError(t, resp.Body.Close())

	srv.SetRateLimit(0, 2)
	rlPatch, err := http.NewRequestWithContext(t.Context(), http.MethodPatch, srv.URL()+"/messages/"+postOut.MessageID, bytes.NewBufferString(payload))
	require.NoError(t, err)
	resp, err = client.Do(rlPatch)
	require.NoError(t, err)
	require.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
	require.Equal(t, "1", resp.Header.Get("Retry-After"))
	require.NoError(t, resp.Body.Close())

	rlDel, err := http.NewRequestWithContext(t.Context(), http.MethodDelete, srv.URL()+"/messages/"+postOut.MessageID, http.NoBody)
	require.NoError(t, err)
	resp, err = client.Do(rlDel)
	require.NoError(t, err)
	require.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
	require.NoError(t, resp.Body.Close())

	// Reset releases an in-flight armed PATCH hold cleanly without cancellation and clears calls.
	resetPost, err := client.Post(srv.URL()+"/messages", "application/json", bytes.NewBufferString(`{"card_id":"c-reset","tenant_id":"alpha","title":"T","body":"v1","version":1}`))
	require.NoError(t, err)
	var resetOut struct {
		MessageID string `json:"message_id"`
	}
	require.NoError(t, json.NewDecoder(resetPost.Body).Decode(&resetOut))
	require.NoError(t, resetPost.Body.Close())

	enteredReset, releaseReset := srv.ArmPatchHold("c-reset")
	defer releaseReset()
	patchStatusCh := make(chan int, 1)
	go func() {
		req, rErr := http.NewRequestWithContext(t.Context(), http.MethodPatch, srv.URL()+"/messages/"+resetOut.MessageID, bytes.NewBufferString(`{"card_id":"c-reset","tenant_id":"alpha","title":"T","body":"v2","version":2}`))
		if rErr != nil {
			patchStatusCh <- 0
			return
		}
		r, dErr := client.Do(req)
		if dErr != nil {
			patchStatusCh <- 0
			return
		}
		code := r.StatusCode
		if cErr := r.Body.Close(); cErr != nil {
			patchStatusCh <- 0
			return
		}
		patchStatusCh <- code
	}()
	<-enteredReset
	srv.Reset()
	require.Equal(t, http.StatusNotFound, <-patchStatusCh)
	require.Empty(t, srv.CallsForCard("c1"))
}

func TestRealRuntimeOps_JetStreamPublishAndInspect(t *testing.T) {
	t.Parallel()
	ns, err := natsserver.NewServer(&natsserver.Options{
		Host:      "127.0.0.1",
		Port:      -1,
		JetStream: true,
		StoreDir:  t.TempDir(),
	})
	require.NoError(t, err)
	go ns.Start()
	require.True(t, ns.ReadyForConnections(5*time.Second))
	defer ns.Shutdown()

	nc, err := nats.Connect(ns.ClientURL())
	require.NoError(t, err)
	defer nc.Close()

	js, err := jetstream.New(nc)
	require.NoError(t, err)
	stream, err := js.CreateStream(t.Context(), jetstream.StreamConfig{
		Name:              StreamName,
		Subjects:          []string{"cards.>"},
		MaxMsgsPerSubject: 1,
		Discard:           jetstream.DiscardOld,
	})
	require.NoError(t, err)
	_, err = stream.CreateOrUpdateConsumer(t.Context(), jetstream.ConsumerConfig{
		Durable:       "renderer-alpha",
		FilterSubject: "cards.alpha.>",
		AckPolicy:     jetstream.AckExplicitPolicy,
	})
	require.NoError(t, err)

	ops := realRuntimeOps{}
	require.NoError(t, ops.PublishWakeup(t.Context(), ns.ClientURL(), "cards.alpha.c1", nil))

	snap, err := ops.InspectStream(t.Context(), ns.ClientURL())
	require.NoError(t, err)
	require.Equal(t, StreamName, snap.Name)
	require.Equal(t, int64(1), snap.MaxMsgsPerSubject)
	require.Equal(t, jetstream.DiscardOld, snap.Discard)
	require.Len(t, snap.Consumers, 1)
	require.Equal(t, "renderer-alpha", snap.Consumers[0].Durable)

	require.Error(t, ops.PublishWakeup(t.Context(), "nats://127.0.0.1:1", "cards.alpha.c1", nil))
	_, err = ops.InspectStream(t.Context(), "nats://127.0.0.1:1")
	require.Error(t, err)

	// Missing stream on live NATS server returns lookup error.
	require.NoError(t, js.DeleteStream(t.Context(), StreamName))
	_, err = ops.InspectStream(t.Context(), ns.ClientURL())
	require.ErrorContains(t, err, "lookup stream")
}

func TestRealRuntimeOps_BuildStartAndRace(t *testing.T) {
	t.Parallel()
	defaults := defaultSuiteDeps()
	require.Positive(t, defaults.pollInterval)
	require.Positive(t, defaults.convergeTimeout)

	var (
		cmdDirs  []string
		cmdCalls [][]string
		procDirs []string
		procEnvs [][]string
	)
	ops := realRuntimeOps{
		runCmd: func(_ context.Context, dir, name string, args ...string) ([]byte, error) {
			cmdDirs = append(cmdDirs, dir)
			cmdCalls = append(cmdCalls, append([]string{name}, args...))
			return []byte("ok"), nil
		},
		startProc: func(_ context.Context, dir, _ string, env []string) (ProcessHandle, error) {
			procDirs = append(procDirs, dir)
			procEnvs = append(procEnvs, env)
			done := make(chan struct{})
			close(done)
			return &fakeProcHandle{done: done}, nil
		},
		healthTimeout:  30 * time.Millisecond,
		healthInterval: 5 * time.Millisecond,
	}

	cpBin, rendBin, cleanup, err := ops.BuildBinaries(t.Context(), "/fake/ws")
	require.NoError(t, err)
	require.Equal(t, []string{"/fake/ws", "/fake/ws"}, cmdDirs)
	require.Equal(t, [][]string{
		{"go", "build", "-o", cpBin, "./cmd/controlplane"},
		{"go", "build", "-o", rendBin, "./cmd/renderer"},
	}, cmdCalls)
	cleanup()

	require.NoError(t, ops.RunRaceTests(t.Context(), "/fake/ws"))
	require.Equal(t, []string{"go", "test", "-race", "./..."}, cmdCalls[2])

	proc, err := ops.StartRenderer(t.Context(), "/fake/ws", rendBin, "alpha", "postgres://db", "nats://n", "http://chat")
	require.NoError(t, err)
	require.NoError(t, proc.Stop(t.Context()))
	require.Equal(t, []string{"/fake/ws"}, procDirs)
	require.Contains(t, procEnvs[0], "TENANT_ID=alpha")
	require.Contains(t, procEnvs[0], "DATABASE_URL=postgres://db")
	require.Contains(t, procEnvs[0], "NATS_URL=nats://n")
	require.Contains(t, procEnvs[0], "CHAT_API_URL=http://chat")

	// Healthz success path: bind HTTP_PORT from env and respond 200 OK.
	okOps := realRuntimeOps{
		startProc: func(startCtx context.Context, dir, _ string, env []string) (ProcessHandle, error) {
			require.Equal(t, "/fake/ws", dir)
			var port string
			for _, kv := range env {
				if p, ok := strings.CutPrefix(kv, "HTTP_PORT="); ok {
					port = p
				}
			}
			var lc net.ListenConfig
			ln, lErr := lc.Listen(startCtx, "tcp", "127.0.0.1:"+port)
			if lErr != nil {
				return nil, lErr
			}
			srv := &http.Server{
				Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(http.StatusOK)
				}),
				ReadHeaderTimeout: time.Second,
			}
			go func() {
				if sErr := srv.Serve(ln); sErr != nil && !errors.Is(sErr, http.ErrServerClosed) {
					return
				}
			}()
			done := make(chan struct{})
			close(done)
			return &fakeProcHandle{
				cancel: func() {
					if cErr := srv.Close(); cErr != nil {
						return
					}
				},
				done: done,
			}, nil
		},
		healthTimeout:  time.Second,
		healthInterval: 5 * time.Millisecond,
	}
	baseURL, cpProc, err := okOps.StartControlPlane(t.Context(), "/fake/ws", cpBin, "postgres://db", "nats://n")
	require.NoError(t, err)
	require.Contains(t, baseURL, "http://127.0.0.1:")
	require.NoError(t, cpProc.Stop(t.Context()))

	// Healthz timeout path.
	_, _, err = ops.StartControlPlane(t.Context(), "/fake/ws", cpBin, "postgres://db", "nats://n")
	require.ErrorContains(t, err, "timed out")

	// Cancelled context path.
	cancelCtx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err = ops.StartControlPlane(cancelCtx, "/fake/ws", cpBin, "postgres://db", "nats://n")
	require.Error(t, err)

	// Command and process failure paths.
	failOps := realRuntimeOps{
		runCmd: func(_ context.Context, _, _ string, _ ...string) ([]byte, error) {
			return []byte("boom"), errors.New("exit 1")
		},
		startProc: func(_ context.Context, _, _ string, _ []string) (ProcessHandle, error) {
			return nil, errors.New("spawn failed")
		},
		healthTimeout:  20 * time.Millisecond,
		healthInterval: 5 * time.Millisecond,
	}
	_, _, _, err = failOps.BuildBinaries(t.Context(), "/fake/ws")
	require.ErrorContains(t, err, "boom")
	require.ErrorContains(t, failOps.RunRaceTests(t.Context(), "/fake/ws"), "boom")
	_, _, err = failOps.StartControlPlane(t.Context(), "/fake/ws", cpBin, "postgres://db", "nats://n")
	require.ErrorContains(t, err, "spawn failed")

	// Default realRuntimeOps error paths with nonexistent binary (immediate ENOENT, no subprocess spawned).
	realOps := newRealRuntimeOps()
	_, err = realOps.runCmd(t.Context(), t.TempDir(), "/nonexistent-beacon-cmd")
	require.Error(t, err)
	_, err = realOps.startProc(t.Context(), t.TempDir(), "/nonexistent-beacon-bin", nil)
	require.Error(t, err)
}

func TestRunSuite_ControlPlaneErrorsFailAllScenarios(t *testing.T) {
	t.Parallel()
	badCP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer badCP.Close()

	done := make(chan struct{})
	close(done)
	rt := newFakeBeaconRuntime()
	rt.inspectErr = errors.New("no stream")

	h := &harness{
		cfg:       SuiteConfig{WorkspaceDir: "/fake", NATSURL: "nats://fake:4222"},
		deps:      testSuiteDeps(rt),
		chat:      NewMockChatServer(),
		client:    badCP.Client(),
		cpURL:     badCP.URL,
		cpProc:    &fakeProcHandle{done: done},
		alphaProc: &fakeProcHandle{done: done},
		betaProc:  &fakeProcHandle{done: done},
	}
	defer h.chat.Close()

	err := h.putCard(t.Context(), "c1", "alpha", "T", "B", 1)
	require.ErrorContains(t, err, "status 500")
	err = h.repostCard(t.Context(), "c1")
	require.ErrorContains(t, err, "status 500")

	for _, fn := range []func(context.Context) (string, error){
		h.runP1, h.runP2, h.runP3, h.runP4, h.runP5, h.runP6, h.runP7, h.runP8, h.runP9, h.runP10,
	} {
		_, scErr := fn(t.Context())
		require.Error(t, scErr)
	}
}

func TestRunSuite_NoRendererConvergenceFails(t *testing.T) {
	t.Parallel()
	okCP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeMockJSON(w, http.StatusOK, cardAck{ID: "c"})
	}))
	defer okCP.Close()

	rt := newFakeBeaconRuntime()
	rt.inspectErr = errors.New("stream missing")
	deps := &suiteDeps{
		ops:             rt,
		pollInterval:    2 * time.Millisecond,
		convergeTimeout: 15 * time.Millisecond,
		holdDuration:    5 * time.Millisecond,
		drainTimeout:    50 * time.Millisecond,
	}

	// Wire a minimal RuntimeOps that returns okCP and no-op renderers.
	noopRT := &noopRendererRuntime{cpURL: okCP.URL, inner: rt}
	deps.ops = noopRT

	rep := RunSuite(t.Context(), SuiteConfig{
		WorkspaceDir: "/fake",
		DatabaseURL:  "postgres://fake",
		NATSURL:      "nats://fake:4222",
		deps:         deps,
	})
	require.False(t, rep.Passed)
	require.Equal(t, 10, rep.FailedCount)
	require.Equal(t, 0, rep.PassedCount)
}

type noopRendererRuntime struct {
	cpURL string
	inner *fakeBeaconRuntime
}

func (n *noopRendererRuntime) BuildBinaries(ctx context.Context, ws string) (string, string, func(), error) {
	return n.inner.BuildBinaries(ctx, ws)
}

func (n *noopRendererRuntime) StartControlPlane(_ context.Context, _, _, _, _ string) (string, ProcessHandle, error) {
	done := make(chan struct{})
	close(done)
	return n.cpURL, &fakeProcHandle{done: done}, nil
}

func (*noopRendererRuntime) StartRenderer(_ context.Context, _, _, _, _, _, _ string) (ProcessHandle, error) {
	done := make(chan struct{})
	close(done)
	return &fakeProcHandle{done: done}, nil
}

func (n *noopRendererRuntime) PublishWakeup(ctx context.Context, u, s string, p []byte) error {
	return n.inner.PublishWakeup(ctx, u, s, p)
}

func (n *noopRendererRuntime) InspectStream(ctx context.Context, u string) (StreamSnapshot, error) {
	return n.inner.InspectStream(ctx, u)
}

func (n *noopRendererRuntime) RunRaceTests(ctx context.Context, ws string) error {
	return n.inner.RunRaceTests(ctx, ws)
}

func TestHarness_ScenarioAssertionFailures(t *testing.T) {
	t.Parallel()
	okCP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeMockJSON(w, http.StatusOK, cardAck{ID: "c"})
	}))
	defer okCP.Close()

	rt := newFakeBeaconRuntime()
	done := make(chan struct{})
	close(done)
	h := &harness{
		cfg:       SuiteConfig{WorkspaceDir: "/fake", NATSURL: "nats://fake:4222"},
		deps:      &suiteDeps{ops: rt, pollInterval: 2 * time.Millisecond, convergeTimeout: 25 * time.Millisecond, holdDuration: 5 * time.Millisecond, drainTimeout: 50 * time.Millisecond},
		chat:      NewMockChatServer(),
		client:    okCP.Client(),
		cpURL:     okCP.URL,
		cpProc:    &fakeProcHandle{done: done},
		alphaProc: &fakeProcHandle{done: done},
		betaProc:  &fakeProcHandle{done: done},
	}
	defer h.chat.Close()

	postMsg := func(cardID, tenantID, body string, version int64) {
		b, err := json.Marshal(chatUpsertPayload{CardID: cardID, TenantID: tenantID, Title: "T", Body: body, Version: version})
		require.NoError(t, err)
		resp, err := h.chat.srv.Client().Post(h.chat.URL()+"/messages", "application/json", bytes.NewReader(b))
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
	}

	// P1 beta did not converge (alpha converged, beta missing).
	h.chat.Reset()
	postMsg("p1-alpha", "alpha", "alpha-v1", 1)
	_, err := h.runP1(t.Context())
	require.ErrorContains(t, err, "beta card did not converge")

	// P1 cross-tenant bleed.
	postMsg("p1-alpha", "beta", "alpha-v1", 1)
	postMsg("p1-beta", "beta", "beta-v1", 1)
	_, err = h.runP1(t.Context())
	require.ErrorContains(t, err, "cross-tenant bleed")

	// P2 too many downstream calls.
	for i := 1; i <= 13; i++ {
		postMsg("p2-burst", "alpha", fmt.Sprintf("burst-%d", i), int64(i))
	}
	postMsg("p2-burst", "alpha", "burst-30", 30)
	_, err = h.runP2(t.Context())
	require.ErrorContains(t, err, "want <= 12")
	h.chat.Reset()

	// P3 repost clobbered (no delete).
	postMsg("p3-repost", "alpha", "initial", 1)
	_, err = h.runP3(t.Context())
	require.ErrorContains(t, err, "repost clobbered")
	h.chat.Reset()

	// P5 regression observed.
	postMsg("p5-mono", "alpha", "v-10", 10)
	postMsg("p5-mono", "alpha", "v-9", 9)
	postMsg("p5-mono", "alpha", "v-10", 10)
	_, err = h.runP5(t.Context())
	require.ErrorContains(t, err, "version regressions")
	h.chat.Reset()

	// P6 beta stop error.
	postMsg("p6-beta", "beta", "before-stop", 1)
	h.betaProc = &fakeProcHandle{done: done, stopErr: errors.New("stop boom")}
	_, err = h.runP6(t.Context())
	require.ErrorContains(t, err, "stop boom")

	// P8 unacked messages remain.
	postMsg("p8-poke", "alpha", "steady", 1)
	rt.inspectSnap.Consumers[0].NumAckPending = 1
	_, err = h.runP8(t.Context())
	require.ErrorContains(t, err, "unacked or pending")

	// P4, P7, P9 timeout waiting for in-flight PATCH.
	postMsg("p4-mid", "alpha", "v1", 1)
	_, err = h.runP4(t.Context())
	require.ErrorContains(t, err, "in-flight PATCH")

	postMsg("p7-kill", "alpha", "v1", 1)
	_, err = h.runP7(t.Context())
	require.ErrorContains(t, err, "p7 in-flight PATCH")

	postMsg("p9-drain", "alpha", "v1", 1)
	_, err = h.runP9(t.Context())
	require.ErrorContains(t, err, "p9 in-flight PATCH")

	// P6 alpha isolation timeout when beta stops cleanly.
	postMsg("p6-beta", "beta", "before-stop", 1)
	h.betaProc = &fakeProcHandle{done: done}
	_, err = h.runP6(t.Context())
	require.ErrorContains(t, err, "alpha did not converge")

	// Bad JSON from controlplane on putCard / repostCard.
	badJSONCP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		if _, wErr := w.Write([]byte("{bad")); wErr != nil {
			return
		}
	}))
	defer badJSONCP.Close()
	badH := &harness{cpURL: badJSONCP.URL, client: badJSONCP.Client()}
	require.ErrorContains(t, badH.putCard(t.Context(), "c", "a", "t", "b", 1), "decode PUT")
	require.ErrorContains(t, badH.repostCard(t.Context(), "c"), "decode POST")

	// Network error on putCard / repostCard.
	netH := &harness{cpURL: "http://127.0.0.1:1", client: okCP.Client()}
	require.Error(t, netH.putCard(t.Context(), "c", "a", "t", "b", 1))
	require.Error(t, netH.repostCard(t.Context(), "c"))

	// P6 restart error after alpha converges.
	h.chat.Reset()
	postMsg("p6-beta", "beta", "before-stop", 1)
	postMsg("p6-alpha", "alpha", "unaffected", 1)
	h.betaProc = &fakeProcHandle{done: done}
	rt.startBetaErr = errors.New("beta restart boom")
	_, err = h.runP6(t.Context())
	require.ErrorContains(t, err, "beta restart boom")
	rt.startBetaErr = nil

	// P6 beta catchup timeout after restart.
	h.betaProc = &fakeProcHandle{done: done}
	_, err = h.runP6(t.Context())
	require.ErrorContains(t, err, "beta did not catch up")
	if h.betaProc != nil {
		require.NoError(t, h.betaProc.Stop(t.Context()))
	}

	// P8 publish error.
	h.chat.Reset()
	postMsg("p8-poke", "alpha", "steady", 1)
	rt.pubErr = errors.New("pub boom")
	_, err = h.runP8(t.Context())
	require.ErrorContains(t, err, "pub boom")
	rt.pubErr = nil

	// P8 empty pokes caused regression.
	h.chat.Reset()
	rt.inspectSnap.Consumers[0].NumAckPending = 0
	postMsg("p8-poke", "alpha", "steady", 2)
	postMsg("p8-poke", "alpha", "steady", 1)
	_, err = h.runP8(t.Context())
	require.ErrorContains(t, err, "empty pokes caused")
}

func TestHarness_MidRenderAndDrainFailures(t *testing.T) {
	t.Parallel()
	var triggerPatch func(cardID, body string, version int64)
	failRepost := false
	okCP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && failRepost {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if r.Method == http.MethodPut && triggerPatch != nil {
			var req struct {
				Body    string `json:"body"`
				Version int64  `json:"version"`
			}
			if decErr := json.NewDecoder(r.Body).Decode(&req); decErr == nil && (req.Body == "v2-kill" || req.Body == "v2-drain" || req.Body == "v2-inflight") {
				id := strings.TrimPrefix(r.URL.Path, "/v1/cards/")
				triggerPatch(id, req.Body, req.Version)
			}
		}
		writeMockJSON(w, http.StatusOK, cardAck{ID: "c"})
	}))
	defer okCP.Close()

	rt := newFakeBeaconRuntime()
	done := make(chan struct{})
	close(done)
	h := &harness{
		cfg:       SuiteConfig{WorkspaceDir: "/fake", NATSURL: "nats://fake:4222"},
		deps:      &suiteDeps{ops: rt, pollInterval: 2 * time.Millisecond, convergeTimeout: 25 * time.Millisecond, holdDuration: 5 * time.Millisecond, drainTimeout: 50 * time.Millisecond},
		chat:      NewMockChatServer(),
		client:    okCP.Client(),
		cpURL:     okCP.URL,
		cpProc:    &fakeProcHandle{done: done},
		alphaProc: &fakeProcHandle{done: done},
		betaProc:  &fakeProcHandle{done: done},
	}
	defer h.chat.Close()

	postMsg := func(cardID, tenantID, body string, version int64) {
		b, err := json.Marshal(chatUpsertPayload{CardID: cardID, TenantID: tenantID, Title: "T", Body: body, Version: version})
		require.NoError(t, err)
		resp, err := h.chat.srv.Client().Post(h.chat.URL()+"/messages", "application/json", bytes.NewReader(b))
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
	}

	// P4, P7, P9 with deterministic in-flight PATCH triggered by controlplane PUT.
	triggerPatch = func(cardID, body string, version int64) {
		msg, ok := h.chat.ActiveMessage(cardID)
		if !ok {
			return
		}
		b, mErr := json.Marshal(chatUpsertPayload{CardID: cardID, TenantID: "alpha", Title: "T", Body: body, Version: version})
		if mErr != nil {
			return
		}
		go func() {
			req, rErr := http.NewRequestWithContext(t.Context(), http.MethodPatch, h.chat.URL()+"/messages/"+msg.MessageID, bytes.NewReader(b))
			if rErr != nil {
				return
			}
			resp, dErr := h.chat.srv.Client().Do(req)
			if dErr == nil {
				if cErr := resp.Body.Close(); cErr != nil {
					return
				}
			}
		}()
	}

	h.chat.Reset()
	postMsg("p4-mid", "alpha", "v1", 1)
	_, err := h.runP4(t.Context())
	require.ErrorContains(t, err, "did not converge")

	// P3 and P4 repostCard error paths.
	failRepost = true
	h.chat.Reset()
	postMsg("p3-repost", "alpha", "initial", 1)
	_, err = h.runP3(t.Context())
	require.ErrorContains(t, err, "status 500")
	h.chat.Reset()
	postMsg("p4-mid", "alpha", "v1", 1)
	_, err = h.runP4(t.Context())
	require.ErrorContains(t, err, "status 500")
	failRepost = false
	h.chat.Reset()
	postMsg("p7-kill", "alpha", "v1", 1)
	h.alphaProc = &fakeProcHandle{done: done}
	rt.startAlphaEr = errors.New("alpha restart boom")
	_, err = h.runP7(t.Context())
	require.ErrorContains(t, err, "alpha restart boom")
	rt.startAlphaEr = nil
	h.chat.Reset()
	postMsg("p7-kill", "alpha", "v1", 1)
	h.alphaProc = &fakeProcHandle{done: done, killErr: errors.New("kill boom")}
	_, err = h.runP7(t.Context())
	require.ErrorContains(t, err, "kill boom")
	h.chat.Reset()
	postMsg("p9-drain", "alpha", "v1", 1)
	h.alphaProc = &fakeProcHandle{done: done}
	origAbortT := triggerPatch
	triggerPatch = func(cardID, body string, version int64) {
		origAbortT(cardID, body, version)
		h.chat.mu.Lock()
		h.chat.abortedPatches++
		h.chat.mu.Unlock()
	}
	_, err = h.runP9(t.Context())
	require.ErrorContains(t, err, "aborted during SIGTERM")
	triggerPatch = origAbortT

	// P7 recovery timeout after restart.
	h.chat.Reset()
	postMsg("p7-kill", "alpha", "v1", 1)
	h.alphaProc = &fakeProcHandle{done: done}
	origTrigger := triggerPatch
	triggerPatch = func(cardID, _ string, _ int64) { origTrigger(cardID, "v1-stale", 1) }
	_, err = h.runP7(t.Context())
	require.ErrorContains(t, err, "did not recover")
	triggerPatch = origTrigger
	if h.alphaProc != nil {
		require.NoError(t, h.alphaProc.Stop(t.Context()))
	}

	h.chat.Reset()
	postMsg("p9-drain", "alpha", "v1", 1)
	h.alphaProc = &fakeProcHandle{done: done, stopErr: errors.New("drain boom")}
	_, err = h.runP9(t.Context())
	require.ErrorContains(t, err, "drain boom")

	h.chat.Reset()
	postMsg("p9-drain", "alpha", "v1", 1)
	h.alphaProc = &fakeProcHandle{done: done}
	_, err = h.runP9(t.Context())
	require.ErrorContains(t, err, "did not complete")

	// P9 restart error after in-flight PATCH completes cleanly.
	h.chat.Reset()
	postMsg("p9-drain", "alpha", "v1", 1)
	h.alphaProc = &fakeProcHandle{done: done}
	rt.startAlphaEr = errors.New("p9 restart boom")
	origT := triggerPatch
	triggerPatch = func(cardID, body string, version int64) {
		origT(cardID, body, version)
		postMsg(cardID, "alpha", body, version)
	}
	_, err = h.runP9(t.Context())
	require.ErrorContains(t, err, "p9 restart boom")
	rt.startAlphaEr = nil
	triggerPatch = nil

	// Cancelled waitUntil returns false.
	cancelCtx, cancel := context.WithCancel(t.Context())
	cancel()
	require.False(t, h.waitUntil(cancelCtx, time.Second, func() bool { return false }))
}

func TestOSProcessHandle_StopAndKill(t *testing.T) {
	t.Parallel()
	cancelCtx, cancel := context.WithCancel(t.Context())
	cancel()
	badURLH := &harness{cpURL: "://bad"}
	require.Error(t, badURLH.putCard(t.Context(), "c", "a", "t", "b", 1))
	require.Error(t, waitForSignal(cancelCtx, make(chan struct{}), time.Second, "timeout"))
	require.ErrorContains(t, waitForSignal(t.Context(), make(chan struct{}), 5*time.Millisecond, "signal timed out"), "signal timed out")
	require.Error(t, sleepCtx(cancelCtx, time.Second))

	closedDone := make(chan struct{})
	close(closedDone)
	osH := &osProcessHandle{
		signal: func(os.Signal) error { return nil },
		kill:   func() error { return nil },
		done:   closedDone,
	}
	require.NoError(t, osH.Stop(t.Context()))
	require.NoError(t, osH.Kill())

	errOSH := &osProcessHandle{
		signal: func(os.Signal) error { return errors.New("sig err") },
		kill:   func() error { return errors.New("kill err") },
		done:   closedDone,
	}
	require.ErrorContains(t, errOSH.Stop(t.Context()), "sig err")
	require.ErrorContains(t, errOSH.Kill(), "kill err")
	killQuiet(errOSH)

	unclosed := make(chan struct{})
	timeoutOSH := &osProcessHandle{
		signal: func(os.Signal) error { return nil },
		kill:   func() error { close(unclosed); return nil },
		done:   unclosed,
	}
	require.ErrorIs(t, timeoutOSH.Stop(cancelCtx), context.Canceled)

	killQuiet(nil)
	stopQuiet(t.Context(), nil)
	stopQuiet(t.Context(), &fakeProcHandle{done: closedDone, stopErr: errors.New("ignore")})
}

func TestHarness_MidScenarioPutErrors(t *testing.T) {
	t.Parallel()
	failBody := ""
	cp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			var req struct {
				Body string `json:"body"`
			}
			if decErr := json.NewDecoder(r.Body).Decode(&req); decErr == nil && req.Body == failBody {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
		}
		writeMockJSON(w, http.StatusOK, cardAck{ID: "c"})
	}))
	defer cp.Close()

	rt := newFakeBeaconRuntime()
	done := make(chan struct{})
	close(done)
	h := &harness{
		cfg:       SuiteConfig{WorkspaceDir: "/fake", NATSURL: "nats://fake:4222"},
		deps:      &suiteDeps{ops: rt, pollInterval: 2 * time.Millisecond, convergeTimeout: 25 * time.Millisecond, holdDuration: 5 * time.Millisecond, drainTimeout: 50 * time.Millisecond},
		chat:      NewMockChatServer(),
		client:    cp.Client(),
		cpURL:     cp.URL,
		cpProc:    &fakeProcHandle{done: done},
		alphaProc: &fakeProcHandle{done: done},
		betaProc:  &fakeProcHandle{done: done},
	}
	defer h.chat.Close()

	postMsg := func(cardID, tenantID, body string, version int64) {
		b, err := json.Marshal(chatUpsertPayload{CardID: cardID, TenantID: tenantID, Title: "T", Body: body, Version: version})
		require.NoError(t, err)
		resp, err := h.chat.srv.Client().Post(h.chat.URL()+"/messages", "application/json", bytes.NewReader(b))
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
	}

	failBody = "after-repost-2"
	postMsg("p3-repost", "alpha", "initial", 1)
	_, err := h.runP3(t.Context())
	require.ErrorContains(t, err, "status 500")

	failBody = "v2-inflight"
	h.chat.Reset()
	postMsg("p4-mid", "alpha", "v1", 1)
	_, err = h.runP4(t.Context())
	require.ErrorContains(t, err, "status 500")

	failBody = "v2-kill"
	h.chat.Reset()
	postMsg("p7-kill", "alpha", "v1", 1)
	_, err = h.runP7(t.Context())
	require.ErrorContains(t, err, "status 500")

	failBody = "v2-drain"
	h.chat.Reset()
	postMsg("p9-drain", "alpha", "v1", 1)
	_, err = h.runP9(t.Context())
	require.ErrorContains(t, err, "status 500")

	failBody = ""
	h.chat.Reset()
	postMsg("p8-poke", "alpha", "steady", 1)
	_, err = h.runP8(t.Context())
	require.ErrorContains(t, err, "after empty pokes")

	failBody = "after-poke"
	h.chat.Reset()
	postMsg("p8-poke", "alpha", "steady", 1)
	_, err = h.runP8(t.Context())
	require.ErrorContains(t, err, "status 500")
}
