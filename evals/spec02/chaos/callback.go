package chaos

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"time"
)

const (
	headerContentType    = "Content-Type"
	headerIdempotencyKey = "Idempotency-Key"
	headerRetryAfter     = "Retry-After"
	mimeJSON             = "application/json"
)

// DispatchPayload matches Forge's outbound dispatch webhook JSON contract.
type DispatchPayload struct {
	DispatchID     string          `json:"dispatch_id"`
	BuildID        string          `json:"build_id"`
	NodeID         string          `json:"node_id"`
	Kind           string          `json:"kind"`
	AttemptContext json.RawMessage `json:"attempt_context,omitempty"`
	Payload        json.RawMessage `json:"payload,omitempty"`
}

// DispatchRecord records a single HTTP POST dispatch received by CallbackServer.
type DispatchRecord struct {
	ReceivedAt     time.Time       `json:"received_at"`
	CancelledAt    time.Time       `json:"cancelled_at,omitempty"`
	Path           string          `json:"path"`
	Headers        http.Header     `json:"headers,omitempty"`
	IdempotencyKey string          `json:"idempotency_key"`
	Payload        DispatchPayload `json:"payload"`
	RawBody        []byte          `json:"-"`
	ResponseStatus int             `json:"response_status"`
}

// FaultRule configures scripted fault behavior for a callback path.
type FaultRule struct {
	// StatusSequence specifies ordered HTTP status codes for successive attempts (1-indexed).
	// Once exhausted, ResponseStatus (or 200 OK) is returned.
	StatusSequence []int
	// ResponseStatus is the default HTTP status when StatusSequence is empty or exhausted (default 200).
	ResponseStatus int
	// TerminalStatus, if non-zero, overrides all attempts with this status code.
	TerminalStatus int
	// RetryAfter sets the Retry-After header on non-2xx responses.
	RetryAfter string
	// Delay adds a fixed per-attempt delay before responding.
	Delay time.Duration
	// Delays specifies per-attempt delays (1-indexed), overriding Delay when present for that attempt.
	Delays []time.Duration
	// Hang holds every attempt open until the request context is cancelled.
	Hang bool
	// HangCount holds the first N attempts open until the request context is cancelled.
	HangCount int
	// OnEntered is signaled (non-blocking) when a request enters the handler.
	OnEntered chan struct{}
	// Release, if non-nil, holds the request until closed or the request context is cancelled.
	Release chan struct{}
	// OnResponded is signaled (non-blocking) after the response is written and flushed.
	OnResponded chan struct{}
}

type routeState struct {
	rule     FaultRule
	attempts int
}

// CallbackServer is a programmable fault-injecting HTTP webhook receiver for Forge dispatches.
type CallbackServer struct {
	server     *http.Server
	listener   net.Listener
	mu         sync.Mutex
	routes     map[string]*routeState
	attempts   []DispatchRecord
	dispatches []DispatchRecord
	notifyCh   chan struct{}
}

// NewCallbackServer starts an HTTP callback server bound to an ephemeral loopback port.
func NewCallbackServer(ctx context.Context) (*CallbackServer, error) {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	cs := &CallbackServer{
		listener: ln,
		routes:   make(map[string]*routeState),
		notifyCh: make(chan struct{}),
	}
	cs.server = &http.Server{
		Handler:           http.HandlerFunc(cs.handle),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		if serveErr := cs.server.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			return
		}
	}()
	return cs, nil
}

// URL returns the base HTTP URL of the callback server.
func (cs *CallbackServer) URL() string {
	return "http://" + cs.listener.Addr().String()
}

// Close shuts down the callback server, force-closing any held or hung connections
// if graceful shutdown does not complete within the timeout.
func (cs *CallbackServer) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := cs.server.Shutdown(ctx); err != nil {
		return cs.server.Close()
	}
	return nil
}

// SetRule configures a FaultRule for the given URL path (e.g. "/cb/node-a").
func (cs *CallbackServer) SetRule(path string, rule FaultRule) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	cs.routes[path] = &routeState{rule: rule}
}

// ClearRule removes any FaultRule configured for the given URL path.
func (cs *CallbackServer) ClearRule(path string) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	delete(cs.routes, path)
}

// Attempts returns a copy of all dispatch attempts received for path (including held/hung/cancelled),
// or all paths if path is empty.
func (cs *CallbackServer) Attempts(path string) []DispatchRecord {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	out := make([]DispatchRecord, 0, len(cs.attempts))
	for _, rec := range cs.attempts {
		if path == "" || rec.Path == path {
			out = append(out, rec)
		}
	}
	return out
}

// Dispatches returns a copy of all completed dispatches recorded for path, or all paths if empty.
func (cs *CallbackServer) Dispatches(path string) []DispatchRecord {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	out := make([]DispatchRecord, 0, len(cs.dispatches))
	for _, rec := range cs.dispatches {
		if path == "" || rec.Path == path {
			out = append(out, rec)
		}
	}
	return out
}

// WaitForDispatches blocks until at least count dispatches are recorded for path or ctx expires.
func (cs *CallbackServer) WaitForDispatches(ctx context.Context, path string, count int) ([]DispatchRecord, error) {
	return cs.waitMatching(ctx, path, func(matched []DispatchRecord) bool {
		return len(matched) >= count
	})
}

// WaitForDispatchesQuiet waits for at least count dispatches on path, then waits a quiet period
// and returns all recorded dispatches for path.
func (cs *CallbackServer) WaitForDispatchesQuiet(ctx context.Context, path string, count int, quiet time.Duration) ([]DispatchRecord, error) {
	recs, err := cs.WaitForDispatches(ctx, path, count)
	if err != nil {
		return recs, err
	}
	if !waitContext(ctx, quiet) {
		return cs.Dispatches(path), ctx.Err()
	}
	return cs.Dispatches(path), nil
}

// WaitForUniqueDispatches blocks until at least uniqueCount distinct non-empty Idempotency-Key
// values are recorded for path (plus a settling window) or ctx expires.
func (cs *CallbackServer) WaitForUniqueDispatches(ctx context.Context, path string, uniqueCount int, settle time.Duration) ([]DispatchRecord, error) {
	recs, err := cs.waitMatching(ctx, path, func(matched []DispatchRecord) bool {
		seen := make(map[string]struct{}, uniqueCount)
		for _, rec := range matched {
			if rec.IdempotencyKey != "" {
				seen[rec.IdempotencyKey] = struct{}{}
			}
		}
		return len(seen) >= uniqueCount
	})
	if err != nil {
		return recs, err
	}
	if !waitContext(ctx, settle) {
		return cs.Dispatches(path), ctx.Err()
	}
	return cs.Dispatches(path), nil
}

func (cs *CallbackServer) waitMatching(ctx context.Context, path string, ready func([]DispatchRecord) bool) ([]DispatchRecord, error) {
	for {
		cs.mu.Lock()
		var matched []DispatchRecord
		for _, rec := range cs.dispatches {
			if path == "" || rec.Path == path {
				matched = append(matched, rec)
			}
		}
		ch := cs.notifyCh
		cs.mu.Unlock()

		if ready(matched) {
			return matched, nil
		}
		select {
		case <-ctx.Done():
			return matched, ctx.Err()
		case <-ch:
		}
	}
}

func (cs *CallbackServer) handle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	arrivedAt := time.Now().UTC()
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		http.Error(w, "read body failed", http.StatusBadRequest)
		return
	}

	rec := buildDispatchRecord(r, body, 0, arrivedAt)
	rule, attempt, attemptIdx := cs.nextAttempt(r.URL.Path, rec)
	signalNonBlocking(rule.OnEntered)

	if rule.Release != nil {
		select {
		case <-rule.Release:
		case <-r.Context().Done():
			cs.markAttemptCancelled(attemptIdx, time.Now().UTC())
			return
		}
	}

	if shouldHang(rule, attempt) {
		<-r.Context().Done()
		cs.markAttemptCancelled(attemptIdx, time.Now().UTC())
		return
	}

	if delay := resolveDelay(rule, attempt); delay > 0 {
		if !waitContext(r.Context(), delay) {
			return
		}
	}

	status, retryAfter := resolveOutcome(rule, attempt)
	rec.ResponseStatus = status

	if retryAfter != "" {
		w.Header().Set(headerRetryAfter, retryAfter)
	}
	w.Header().Set(headerContentType, mimeJSON)
	w.WriteHeader(status)
	if _, writeErr := io.WriteString(w, `{"ok":true}`); writeErr != nil {
		return
	}
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	cs.record(rec)
	signalNonBlocking(rule.OnResponded)
}

func (cs *CallbackServer) nextAttempt(path string, attemptRec DispatchRecord) (FaultRule, int, int) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	idx := len(cs.attempts)
	cs.attempts = append(cs.attempts, attemptRec)
	st, ok := cs.routes[path]
	if !ok {
		return FaultRule{ResponseStatus: http.StatusOK}, 1, idx
	}
	st.attempts++
	return st.rule, st.attempts, idx
}

func (cs *CallbackServer) markAttemptCancelled(idx int, at time.Time) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if idx >= 0 && idx < len(cs.attempts) {
		cs.attempts[idx].CancelledAt = at
	}
}

func (cs *CallbackServer) record(rec DispatchRecord) {
	cs.mu.Lock()
	cs.dispatches = append(cs.dispatches, rec)
	close(cs.notifyCh)
	cs.notifyCh = make(chan struct{})
	cs.mu.Unlock()
}

func shouldHang(rule FaultRule, attempt int) bool {
	return rule.Hang || (rule.HangCount > 0 && attempt <= rule.HangCount)
}

func resolveDelay(rule FaultRule, attempt int) time.Duration {
	if attempt > 0 && attempt <= len(rule.Delays) {
		return rule.Delays[attempt-1]
	}
	return rule.Delay
}

func resolveOutcome(rule FaultRule, attempt int) (int, string) {
	if rule.TerminalStatus > 0 {
		return rule.TerminalStatus, rule.RetryAfter
	}
	if attempt > 0 && attempt <= len(rule.StatusSequence) {
		status := rule.StatusSequence[attempt-1]
		if status == 0 {
			status = http.StatusOK
		}
		if status >= 400 {
			return status, rule.RetryAfter
		}
		return status, ""
	}
	if rule.ResponseStatus > 0 {
		if rule.ResponseStatus >= 400 {
			return rule.ResponseStatus, rule.RetryAfter
		}
		return rule.ResponseStatus, ""
	}
	return http.StatusOK, ""
}

func buildDispatchRecord(r *http.Request, body []byte, status int, receivedAt time.Time) DispatchRecord {
	var parsed DispatchPayload
	if err := json.Unmarshal(body, &parsed); err != nil {
		parsed = DispatchPayload{}
	}
	return DispatchRecord{
		ReceivedAt:     receivedAt,
		Path:           r.URL.Path,
		Headers:        r.Header.Clone(),
		IdempotencyKey: r.Header.Get(headerIdempotencyKey),
		Payload:        parsed,
		RawBody:        body,
		ResponseStatus: status,
	}
}

func signalNonBlocking(ch chan struct{}) {
	if ch == nil {
		return
	}
	select {
	case ch <- struct{}{}:
	default:
	}
}

func waitContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

var errNoTargets = errors.New("at least one target URL is required")
