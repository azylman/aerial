package chaos

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type stubCmdRunner struct {
	runFn func(ctx context.Context, dir, name string, args ...string) (string, error)
}

func (s stubCmdRunner) Run(ctx context.Context, dir, name string, args ...string) (string, error) {
	return s.runFn(ctx, dir, name, args...)
}

type fakeRelayState struct {
	mu     sync.Mutex
	seq    map[string]int64
	items  map[string]*itemResp
	byKey  map[string][]string
	idem   map[string]string
	client *http.Client
}

func newFakeRelayState(t *testing.T) *fakeRelayState {
	t.Helper()
	return &fakeRelayState{
		seq:    make(map[string]int64),
		items:  make(map[string]*itemResp),
		byKey:  make(map[string][]string),
		idem:   make(map[string]string),
		client: newTestClient(t),
	}
}

func (s *fakeRelayState) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /v1/keys/{key}/items", s.handleCreateItem)
	mux.HandleFunc("GET /v1/keys/{key}/items", s.handleListItems)
	mux.HandleFunc("GET /v1/items/{id}", s.handleGetItem)
	mux.HandleFunc("POST /v1/items/{id}/cancel", s.handleCancelItem)
	mux.HandleFunc("POST /v1/keys/{key}/cancel-active", s.handleCancelActive)
	mux.HandleFunc("POST /v1/items/{id}/complete", s.handleCompleteItem)
	return mux
}

func (s *fakeRelayState) handleCreateItem(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	var req createItemReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	if req.IdempotencyKey != "" {
		if existingID, ok := s.idem[key+"|"+req.IdempotencyKey]; ok {
			cp := *s.items[existingID]
			s.mu.Unlock()
			writeJSON(w, http.StatusOK, cp)
			return
		}
	}
	if req.SupersedePending {
		for _, id := range s.byKey[key] {
			if it := s.items[id]; it.Status == statusPending {
				it.Status = statusCancelled
			}
		}
	}
	s.seq[key]++
	seq := s.seq[key]
	id := req.ID
	if id == "" {
		id = fmt.Sprintf("%s-%d", key, seq)
	}
	item := &itemResp{
		ID:          id,
		Key:         key,
		Status:      statusPending,
		Sequence:    seq,
		AttemptID:   "att-" + id,
		CallbackURL: req.CallbackURL,
	}
	s.items[id] = item
	s.byKey[key] = append(s.byKey[key], id)
	if req.IdempotencyKey != "" {
		s.idem[key+"|"+req.IdempotencyKey] = id
	}
	s.advanceLocked(key, req.TimeoutSeconds)
	cp := *item
	s.mu.Unlock()
	writeJSON(w, http.StatusCreated, cp)
}

func (s *fakeRelayState) handleListItems(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	s.mu.Lock()
	out := make([]itemResp, 0, len(s.byKey[key]))
	for _, id := range s.byKey[key] {
		out = append(out, *s.items[id])
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}

func (s *fakeRelayState) handleGetItem(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	it, ok := s.items[id]
	if !ok {
		s.mu.Unlock()
		w.WriteHeader(http.StatusNotFound)
		return
	}
	cp := *it
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, cp)
}

func (s *fakeRelayState) handleCancelItem(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	it, ok := s.items[id]
	if !ok {
		s.mu.Unlock()
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if it.Status == statusPending || it.Status == statusRunning {
		wasRunning := it.Status == statusRunning
		it.Status = statusCancelled
		if wasRunning {
			s.advanceLocked(it.Key, 0)
		}
	}
	cp := *it
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, cp)
}

func (s *fakeRelayState) handleCancelActive(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	s.mu.Lock()
	var cancelled *itemResp
	for _, id := range s.byKey[key] {
		it := s.items[id]
		if it.Status != statusRunning {
			continue
		}
		it.Status = statusCancelled
		cp := *it
		cancelled = &cp
		s.advanceLocked(key, 0)
		break
	}
	s.mu.Unlock()
	if cancelled != nil {
		writeJSON(w, http.StatusOK, cancelled)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *fakeRelayState) handleCompleteItem(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req completeItemReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	it, ok := s.items[id]
	if !ok {
		s.mu.Unlock()
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if it.Status == statusRunning && (req.AttemptID == "" || req.AttemptID == it.AttemptID) {
		it.Status = req.Status
		s.advanceLocked(it.Key, 0)
	}
	cp := *it
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, cp)
}

func (s *fakeRelayState) handleEvent(raw []byte) {
	var ev queueEvent
	if err := json.Unmarshal(raw, &ev); err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[ev.ItemID]
	if !ok || it.Status != statusRunning {
		return
	}
	if ev.AttemptID != "" && ev.AttemptID != it.AttemptID {
		return
	}
	switch ev.EventType {
	case eventItemCompleted:
		it.Status = statusCompleted
	case eventItemFailed:
		it.Status = statusFailed
	default:
		return
	}
	s.advanceLocked(it.Key, 0)
}

func (s *fakeRelayState) advanceLocked(key string, timeoutSeconds int) {
	for _, id := range s.byKey[key] {
		if s.items[id].Status == statusRunning {
			return
		}
	}
	for _, id := range s.byKey[key] {
		it := s.items[id]
		if it.Status == statusPending {
			it.Status = statusRunning
			cp := *it
			go s.dispatchItem(cp, timeoutSeconds)
			return
		}
	}
}

func (s *fakeRelayState) dispatchItem(it itemResp, timeoutSeconds int) {
	payload, err := json.Marshal(DispatchPayload{
		AttemptID: it.AttemptID,
		ItemID:    it.ID,
		Key:       it.Key,
		Sequence:  it.Sequence,
	})
	if err != nil {
		return
	}
	idemKey := it.Key + ":" + it.ID + ":" + it.AttemptID
	for range 10 {
		req, err := http.NewRequest(http.MethodPost, it.CallbackURL, bytes.NewReader(payload))
		if err != nil {
			return
		}
		req.Header.Set(headerContentType, mimeJSON)
		req.Header.Set("Idempotency-Key", idemKey)
		resp, err := s.client.Do(req)
		if err != nil {
			<-time.After(15 * time.Millisecond)
			continue
		}
		code := resp.StatusCode
		retryAfter := resp.Header.Get("Retry-After")
		if closeErr := resp.Body.Close(); closeErr != nil {
			return
		}
		if code >= 200 && code < 300 {
			if timeoutSeconds > 0 {
				time.AfterFunc(time.Duration(timeoutSeconds)*20*time.Millisecond, func() {
					s.mu.Lock()
					if cur := s.items[it.ID]; cur != nil && cur.Status == statusRunning {
						cur.Status = statusFailed
						s.advanceLocked(it.Key, 0)
					}
					s.mu.Unlock()
				})
			}
			return
		}
		if code == http.StatusBadRequest || code == http.StatusNotFound {
			s.mu.Lock()
			if cur := s.items[it.ID]; cur != nil && cur.Status == statusRunning {
				cur.Status = statusFailed
				s.advanceLocked(it.Key, 0)
			}
			s.mu.Unlock()
			return
		}
		if code == http.StatusTooManyRequests && retryAfter != "" {
			<-time.After(40 * time.Millisecond)
			continue
		}
		<-time.After(10 * time.Millisecond)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set(headerContentType, mimeJSON)
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
	}
}

type fakeHandle struct {
	ProcessHandle

	srv  *httptest.Server
	logs string
}

func (f *fakeHandle) BaseURL() string              { return f.srv.URL }
func (*fakeHandle) RestateURL() string             { return "" }
func (*fakeHandle) PID() int                       { return 12345 }
func (f *fakeHandle) Stop(_ context.Context) error { f.srv.Close(); return nil }
func (f *fakeHandle) Kill() error                  { f.srv.Close(); return nil }
func (f *fakeHandle) Logs() string                 { return f.logs }

type fakePublisher struct {
	state *fakeRelayState
}

func (*fakePublisher) EnsureStream(_ context.Context) error { return nil }
func (p *fakePublisher) Publish(_ context.Context, _ string, payload []byte) error {
	p.state.handleEvent(payload)
	return nil
}

func (*fakePublisher) InspectStreamConsumers(_ context.Context) (ConsumerStats, error) {
	return ConsumerStats{ConsumerCount: 1, NumAckPending: 0}, nil
}

func TestRunSuiteEndToEndWithFakeRelay(t *testing.T) {
	t.Parallel()

	state := newFakeRelayState(t)
	replayAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/deployments") {
			writeJSON(w, http.StatusOK, map[string]any{"deployments": []any{map[string]any{"id": "dp-1"}}})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer replayAdmin.Close()

	report := RunSuite(t.Context(), SuiteConfig{
		WorkspaceDir:            t.TempDir(),
		BinaryPath:              "/bin/fake-relay",
		DatabaseURL:             "postgres://fake",
		NATSURL:                 "nats://fake:4222",
		RestateReplayIngressURL: "http://127.0.0.1:8080",
		RestateReplayAdminURL:   replayAdmin.URL,
		Publisher:               &fakePublisher{state: state},
		CmdRunner: stubCmdRunner{
			runFn: func(_ context.Context, _, _ string, _ ...string) (string, error) {
				return "ok", nil
			},
		},
		StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
			srv := httptest.NewServer(state.handler())
			return &fakeHandle{srv: srv}, nil
		},
		Scale: ScaleConfig{
			Dispatch503Failures:  2,
			RetryAfterSeconds:    "1",
			RetryAfterMinWait:    20 * time.Millisecond,
			ItemTimeoutSeconds:   1,
			ItemTimeoutMaxWait:   2 * time.Second,
			CrashRecoveryMaxWait: 2 * time.Second,
			DrainTimeout:         2 * time.Second,
			ScaleKeyCount:        5,
			SlowCallbackDelay:    30 * time.Millisecond,
			CanaryMaxLatency:     1 * time.Second,
			QuietWindow:          20 * time.Millisecond,
			PollInterval:         5 * time.Millisecond,
			ScenarioTimeout:      10 * time.Second,
		},
	})

	require.Equal(t, "spec-03-relay", report.Spec)
	for _, sc := range report.Scenarios {
		require.Truef(t, sc.Passed, "scenario %s failed: %s", sc.ID, sc.Detail)
	}
	require.True(t, report.Passed)
	require.Equal(t, 10, report.PassedCount)
	require.Equal(t, 0, report.FailedCount)
}

func TestRunSuiteInitFailure(t *testing.T) {
	t.Parallel()

	report := RunSuite(t.Context(), SuiteConfig{
		CmdRunner: stubCmdRunner{
			runFn: func(_ context.Context, _, _ string, _ ...string) (string, error) {
				return "", errors.New("build failed")
			},
		},
	})
	require.False(t, report.Passed)
	require.Equal(t, 1, report.FailedCount)
	require.Equal(t, "INIT", report.Scenarios[0].ID)
}
