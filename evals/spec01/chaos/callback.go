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

// Delivery records a single HTTP callback received by CallbackServer.
type Delivery struct {
	Path           string          `json:"path"`
	TriggerKind    string          `json:"trigger_kind"`
	TriggerID      string          `json:"trigger_id"`
	OccurrenceID   string          `json:"occurrence_id"`
	DeliveryID     string          `json:"delivery_id"`
	IdempotencyKey string          `json:"idempotency_key"`
	Payload        json.RawMessage `json:"payload,omitempty"`
	Event          json.RawMessage `json:"event,omitempty"`
	RawBody        []byte          `json:"-"`
	StatusCode     int             `json:"status_code"`
	ReceivedAt     time.Time       `json:"received_at"`
}

// RouteBarrier provides deterministic synchronization channels for a callback route.
type RouteBarrier struct {
	OnEntered   chan struct{}
	OnResponded chan struct{}
	Release     chan struct{}
}

// NewRouteBarrier creates a RouteBarrier with buffered notification channels.
func NewRouteBarrier() *RouteBarrier {
	return &RouteBarrier{
		OnEntered:   make(chan struct{}, 16),
		OnResponded: make(chan struct{}, 16),
	}
}

// FaultRule configures scripted fault behavior for a callback path.
type FaultRule struct {
	FailCount      int
	FailStatus     int
	RetryAfter     string
	TerminalStatus int
	HangCount      int
	Hang           bool
	Delay          time.Duration
	ResponseStatus int
	Barrier        *RouteBarrier
}

type routeState struct {
	rule     FaultRule
	attempts int
}

type callbackPayload struct {
	DeliveryID   string          `json:"delivery_id"`
	TriggerKind  string          `json:"trigger_kind"`
	TriggerID    string          `json:"trigger_id"`
	OccurrenceID string          `json:"occurrence_id"`
	Payload      json.RawMessage `json:"payload"`
	Event        json.RawMessage `json:"event"`
}

// CallbackServer is a programmable fault-injecting HTTP callback receiver.
type CallbackServer struct {
	server     *http.Server
	listener   net.Listener
	mu         sync.Mutex
	routes     map[string]*routeState
	attempts   []Delivery
	deliveries []Delivery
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

// Close shuts down the callback server.
func (cs *CallbackServer) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return cs.server.Shutdown(ctx)
}

// SetRule configures a FaultRule for the given URL path (e.g. "/cb/c1").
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

// Attempts returns a copy of all callback attempts received for the given path
// (including held, hung, or canceled attempts), or all paths if empty.
func (cs *CallbackServer) Attempts(path string) []Delivery {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	out := make([]Delivery, 0, len(cs.attempts))
	for _, d := range cs.attempts {
		if path == "" || d.Path == path {
			out = append(out, d)
		}
	}
	return out
}

// Deliveries returns a copy of all recorded deliveries for the given path, or all paths if empty.
func (cs *CallbackServer) Deliveries(path string) []Delivery {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	out := make([]Delivery, 0, len(cs.deliveries))
	for _, d := range cs.deliveries {
		if path == "" || d.Path == path {
			out = append(out, d)
		}
	}
	return out
}

// WaitForUniqueDeliveries blocks until at least uniqueCount distinct non-empty
// Idempotency-Key values are recorded for path (plus a settling window) or ctx expires.
func (cs *CallbackServer) WaitForUniqueDeliveries(ctx context.Context, path string, uniqueCount int, settle time.Duration) ([]Delivery, error) {
	for {
		cs.mu.Lock()
		var matched []Delivery
		seen := make(map[string]struct{}, uniqueCount)
		for _, d := range cs.deliveries {
			if path == "" || d.Path == path {
				matched = append(matched, d)
				if d.IdempotencyKey != "" {
					seen[d.IdempotencyKey] = struct{}{}
				}
			}
		}
		ch := cs.notifyCh
		cs.mu.Unlock()

		if len(seen) >= uniqueCount {
			if !waitContext(ctx, settle) {
				return cs.Deliveries(path), ctx.Err()
			}
			return cs.Deliveries(path), nil
		}
		select {
		case <-ctx.Done():
			return matched, ctx.Err()
		case <-ch:
		}
	}
}

// WaitForDeliveries blocks until at least count deliveries are recorded for path or ctx expires.
func (cs *CallbackServer) WaitForDeliveries(ctx context.Context, path string, count int) ([]Delivery, error) {
	for {
		cs.mu.Lock()
		matched := make([]Delivery, 0, count)
		for _, d := range cs.deliveries {
			if path == "" || d.Path == path {
				matched = append(matched, d)
			}
		}
		ch := cs.notifyCh
		cs.mu.Unlock()

		if len(matched) >= count {
			return matched, nil
		}
		select {
		case <-ctx.Done():
			return matched, ctx.Err()
		case <-ch:
		}
	}
}

// WaitForDeliveriesQuiet waits for at least count deliveries on path, then waits a quiet period
// and returns all recorded deliveries for path.
func (cs *CallbackServer) WaitForDeliveriesQuiet(ctx context.Context, path string, count int, quiet time.Duration) ([]Delivery, error) {
	dels, err := cs.WaitForDeliveries(ctx, path, count)
	if err != nil {
		return dels, err
	}
	if !waitContext(ctx, quiet) {
		return cs.Deliveries(path), ctx.Err()
	}
	return cs.Deliveries(path), nil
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

	del := buildDelivery(r, body, 0, arrivedAt)
	rule, attempt := cs.nextAttempt(r.URL.Path, del)
	signalNonBlocking(rule.Barrier, true)

	if rule.Barrier != nil && rule.Barrier.Release != nil {
		select {
		case <-rule.Barrier.Release:
		case <-r.Context().Done():
			return
		}
	}

	if shouldHang(rule, attempt) {
		<-r.Context().Done()
		return
	}

	if rule.Delay > 0 {
		if !waitContext(r.Context(), rule.Delay) {
			return
		}
	}

	status, retryAfter := resolveOutcome(rule, attempt)
	del.StatusCode = status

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
	cs.record(del)
	signalNonBlocking(rule.Barrier, false)
}

func (cs *CallbackServer) nextAttempt(path string, attemptDel Delivery) (FaultRule, int) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	cs.attempts = append(cs.attempts, attemptDel)
	st, ok := cs.routes[path]
	if !ok {
		return FaultRule{ResponseStatus: http.StatusOK}, 1
	}
	st.attempts++
	return st.rule, st.attempts
}

func (cs *CallbackServer) record(d Delivery) {
	cs.mu.Lock()
	cs.deliveries = append(cs.deliveries, d)
	close(cs.notifyCh)
	cs.notifyCh = make(chan struct{})
	cs.mu.Unlock()
}

func shouldHang(rule FaultRule, attempt int) bool {
	return rule.Hang || (rule.HangCount > 0 && attempt <= rule.HangCount)
}

func resolveOutcome(rule FaultRule, attempt int) (int, string) {
	if rule.TerminalStatus > 0 {
		return rule.TerminalStatus, rule.RetryAfter
	}
	if rule.FailCount > 0 && attempt <= rule.FailCount {
		status := rule.FailStatus
		if status == 0 {
			status = http.StatusServiceUnavailable
		}
		return status, rule.RetryAfter
	}
	if rule.ResponseStatus > 0 {
		return rule.ResponseStatus, ""
	}
	return http.StatusOK, ""
}

func buildDelivery(r *http.Request, body []byte, status int, receivedAt time.Time) Delivery {
	var parsed callbackPayload
	if err := json.Unmarshal(body, &parsed); err != nil {
		parsed = callbackPayload{}
	}
	return Delivery{
		Path:           r.URL.Path,
		TriggerKind:    parsed.TriggerKind,
		TriggerID:      parsed.TriggerID,
		OccurrenceID:   parsed.OccurrenceID,
		DeliveryID:     parsed.DeliveryID,
		IdempotencyKey: r.Header.Get(headerIdempotencyKey),
		Payload:        parsed.Payload,
		Event:          parsed.Event,
		RawBody:        body,
		StatusCode:     status,
		ReceivedAt:     receivedAt,
	}
}

func signalNonBlocking(b *RouteBarrier, entered bool) {
	if b == nil {
		return
	}
	ch := b.OnResponded
	if entered {
		ch = b.OnEntered
	}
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
