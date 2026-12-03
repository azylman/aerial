package chaos

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ChatMessage represents a message stored in the mock external Chat API.
type ChatMessage struct {
	MessageID string `json:"message_id"`
	CardID    string `json:"card_id"`
	TenantID  string `json:"tenant_id"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Version   int64  `json:"version"`
	Deleted   bool   `json:"deleted"`
}

// ChatCall records an HTTP request received by the mock external Chat API.
type ChatCall struct {
	Method         string
	Path           string
	RendererTenant string
	MessageID      string
	CardID         string
	TenantID       string
	Title          string
	Body           string
	Version        int64
	StatusCode     int
	RetryAfterSecs int
	At             time.Time
}

type chatUpsertPayload struct {
	CardID   string `json:"card_id"`
	TenantID string `json:"tenant_id"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	Version  int64  `json:"version"`
}

type patchHold struct {
	entered   chan struct{}
	release   chan struct{}
	enterOnce sync.Once
	relOnce   sync.Once
}

// MockChatServer simulates a rate-limited external Chat API for Beacon chaos scenarios.
type MockChatServer struct {
	srv *httptest.Server

	mu             sync.Mutex
	calls          []ChatCall
	messages       map[string]*ChatMessage
	activeByCard   map[string]string
	maxVersion     map[string]int64
	regressions    map[string]int
	deletedByCard  map[string]int
	retryAfterSecs int
	remaining429   int
	remaining503   int
	patchHolds     map[string]*patchHold
	activeHolds    []*patchHold
	abortedPatches int
	msgSeq         atomic.Int64
}

// NewMockChatServer starts an httptest.Server implementing the Beacon Chat API contract.
func NewMockChatServer() *MockChatServer {
	m := &MockChatServer{
		messages:      make(map[string]*ChatMessage),
		activeByCard:  make(map[string]string),
		maxVersion:    make(map[string]int64),
		regressions:   make(map[string]int),
		deletedByCard: make(map[string]int),
		patchHolds:    make(map[string]*patchHold),
	}
	m.srv = httptest.NewServer(m.routes())
	return m
}

// URL returns the base URL of the mock Chat API server.
func (m *MockChatServer) URL() string {
	return m.srv.URL
}

// TenantURL returns a tenant-tagged base URL so the mock server can attribute calls to a specific renderer process.
func (m *MockChatServer) TenantURL(tenantID string) string {
	return m.srv.URL + "/t/" + tenantID
}

// CrossTenantCalls returns the number of Chat API calls for cardID that came from another tenant's renderer or payload.
func (m *MockChatServer) CrossTenantCalls(cardID, expectedTenant string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	for _, c := range m.calls {
		if c.CardID != cardID {
			continue
		}
		if (c.RendererTenant != "" && c.RendererTenant != expectedTenant) || (c.TenantID != "" && c.TenantID != expectedTenant) {
			count++
		}
	}
	return count
}

// Close shuts down the mock Chat API server.
func (m *MockChatServer) Close() {
	m.srv.Close()
}

// Reset clears all recorded calls, messages, fault injections, and holds.
func (m *MockChatServer) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, h := range m.patchHolds {
		h.relOnce.Do(func() { close(h.release) })
	}
	for _, h := range m.activeHolds {
		h.relOnce.Do(func() { close(h.release) })
	}
	m.calls = nil
	m.messages = make(map[string]*ChatMessage)
	m.activeByCard = make(map[string]string)
	m.maxVersion = make(map[string]int64)
	m.regressions = make(map[string]int)
	m.deletedByCard = make(map[string]int)
	m.retryAfterSecs = 0
	m.remaining429 = 0
	m.remaining503 = 0
	m.patchHolds = make(map[string]*patchHold)
	m.activeHolds = nil
	m.abortedPatches = 0
}

// SetRateLimit configures the next remaining429 requests (or all requests when < 0) to return 429.
func (m *MockChatServer) SetRateLimit(retryAfterSecs, remaining429 int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.retryAfterSecs = retryAfterSecs
	m.remaining429 = remaining429
}

// SetTransient503 configures the next remaining503 requests to return 503 Service Unavailable.
func (m *MockChatServer) SetTransient503(remaining503 int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.remaining503 = remaining503
}

// ArmPatchHold pauses the next PATCH request for cardID until release() is called.
func (m *MockChatServer) ArmPatchHold(cardID string) (entered <-chan struct{}, release func()) {
	h := &patchHold{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	m.mu.Lock()
	m.patchHolds[cardID] = h
	m.mu.Unlock()
	return h.entered, func() {
		h.relOnce.Do(func() { close(h.release) })
	}
}

// CallsForCard returns a snapshot of all recorded Chat API calls for cardID.
func (m *MockChatServer) CallsForCard(cardID string) []ChatCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []ChatCall
	for _, c := range m.calls {
		if c.CardID == cardID {
			out = append(out, c)
		}
	}
	return out
}

// ActiveMessage returns the currently active (non-deleted) message for cardID.
func (m *MockChatServer) ActiveMessage(cardID string) (ChatMessage, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	msgID, ok := m.activeByCard[cardID]
	if !ok || msgID == "" {
		return ChatMessage{}, false
	}
	msg, ok := m.messages[msgID]
	if !ok || msg.Deleted {
		return ChatMessage{}, false
	}
	return *msg, true
}

// DeletedCount returns the number of DELETE calls observed for cardID.
func (m *MockChatServer) DeletedCount(cardID string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.deletedByCard[cardID]
}

// Regressions returns the number of version regressions observed for cardID.
func (m *MockChatServer) Regressions(cardID string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.regressions[cardID]
}

// AbortedPatchCount returns the number of held PATCH calls whose request context was cancelled.
func (m *MockChatServer) AbortedPatchCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.abortedPatches
}

func (m *MockChatServer) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /messages", m.handlePost)
	mux.HandleFunc("PATCH /messages/{id}", m.handlePatch)
	mux.HandleFunc("DELETE /messages/{id}", m.handleDelete)
	mux.HandleFunc("POST /t/{renderer_tenant}/messages", m.handlePost)
	mux.HandleFunc("PATCH /t/{renderer_tenant}/messages/{id}", m.handlePatch)
	mux.HandleFunc("DELETE /t/{renderer_tenant}/messages/{id}", m.handleDelete)
	return mux
}

func (m *MockChatServer) checkFaultInjection(w http.ResponseWriter) (code, retryAfterSecs int, injected bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.remaining429 != 0 {
		if m.remaining429 > 0 {
			m.remaining429--
		}
		secs := m.retryAfterSecs
		if secs <= 0 {
			secs = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		w.WriteHeader(http.StatusTooManyRequests)
		return http.StatusTooManyRequests, secs, true
	}
	if m.remaining503 > 0 {
		m.remaining503--
		w.WriteHeader(http.StatusServiceUnavailable)
		return http.StatusServiceUnavailable, 0, true
	}
	return 0, 0, false
}

func (m *MockChatServer) handlePost(w http.ResponseWriter, r *http.Request) {
	var req chatUpsertPayload
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	rendererTenant := r.PathValue("renderer_tenant")
	if code, retryAfter, injected := m.checkFaultInjection(w); injected {
		m.recordCall(ChatCall{
			Method: http.MethodPost, Path: r.URL.Path, RendererTenant: rendererTenant, CardID: req.CardID,
			TenantID: req.TenantID, Title: req.Title, Body: req.Body,
			Version: req.Version, StatusCode: code, RetryAfterSecs: retryAfter, At: time.Now(),
		})
		return
	}

	msgID := fmt.Sprintf("msg-%d", m.msgSeq.Add(1))
	m.mu.Lock()
	if req.Version < m.maxVersion[req.CardID] {
		m.regressions[req.CardID]++
	} else if req.Version > m.maxVersion[req.CardID] {
		m.maxVersion[req.CardID] = req.Version
	}
	m.messages[msgID] = &ChatMessage{
		MessageID: msgID,
		CardID:    req.CardID,
		TenantID:  req.TenantID,
		Title:     req.Title,
		Body:      req.Body,
		Version:   req.Version,
	}
	m.activeByCard[req.CardID] = msgID
	m.calls = append(m.calls, ChatCall{
		Method: http.MethodPost, Path: r.URL.Path, RendererTenant: rendererTenant, MessageID: msgID,
		CardID: req.CardID, TenantID: req.TenantID, Title: req.Title,
		Body: req.Body, Version: req.Version, StatusCode: http.StatusCreated, At: time.Now(),
	})
	m.mu.Unlock()

	writeMockJSON(w, http.StatusCreated, map[string]string{"message_id": msgID})
}

func (m *MockChatServer) handlePatch(w http.ResponseWriter, r *http.Request) {
	msgID := r.PathValue("id")
	var req chatUpsertPayload
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	rendererTenant := r.PathValue("renderer_tenant")
	if code, retryAfter, injected := m.checkFaultInjection(w); injected {
		m.recordCall(ChatCall{
			Method: http.MethodPatch, Path: r.URL.Path, RendererTenant: rendererTenant, MessageID: msgID,
			CardID: req.CardID, TenantID: req.TenantID, Title: req.Title,
			Body: req.Body, Version: req.Version, StatusCode: code, RetryAfterSecs: retryAfter, At: time.Now(),
		})
		return
	}

	m.mu.Lock()
	hold := m.patchHolds[req.CardID]
	if hold != nil {
		delete(m.patchHolds, req.CardID)
		m.activeHolds = append(m.activeHolds, hold)
	}
	m.mu.Unlock()

	if hold != nil {
		hold.enterOnce.Do(func() { close(hold.entered) })
		select {
		case <-hold.release:
		case <-r.Context().Done():
			m.mu.Lock()
			m.abortedPatches++
			m.mu.Unlock()
			return
		}
	}

	m.mu.Lock()
	msg, ok := m.messages[msgID]
	if !ok || msg.Deleted {
		m.calls = append(m.calls, ChatCall{
			Method: http.MethodPatch, Path: r.URL.Path, RendererTenant: rendererTenant, MessageID: msgID,
			CardID: req.CardID, TenantID: req.TenantID, Title: req.Title,
			Body: req.Body, Version: req.Version, StatusCode: http.StatusNotFound, At: time.Now(),
		})
		m.mu.Unlock()
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if req.Version < m.maxVersion[req.CardID] {
		m.regressions[req.CardID]++
	} else if req.Version > m.maxVersion[req.CardID] {
		m.maxVersion[req.CardID] = req.Version
	}
	msg.Title = req.Title
	msg.Body = req.Body
	msg.Version = req.Version
	m.calls = append(m.calls, ChatCall{
		Method: http.MethodPatch, Path: r.URL.Path, RendererTenant: rendererTenant, MessageID: msgID,
		CardID: req.CardID, TenantID: req.TenantID, Title: req.Title,
		Body: req.Body, Version: req.Version, StatusCode: http.StatusOK, At: time.Now(),
	})
	m.mu.Unlock()

	writeMockJSON(w, http.StatusOK, map[string]string{"message_id": msgID})
}

func (m *MockChatServer) handleDelete(w http.ResponseWriter, r *http.Request) {
	msgID := strings.TrimSpace(r.PathValue("id"))
	rendererTenant := r.PathValue("renderer_tenant")
	if code, retryAfter, injected := m.checkFaultInjection(w); injected {
		m.mu.Lock()
		cardID := ""
		tenantID := ""
		if msg, ok := m.messages[msgID]; ok {
			cardID = msg.CardID
			tenantID = msg.TenantID
		}
		m.calls = append(m.calls, ChatCall{
			Method: http.MethodDelete, Path: r.URL.Path, RendererTenant: rendererTenant, MessageID: msgID,
			CardID: cardID, TenantID: tenantID, StatusCode: code, RetryAfterSecs: retryAfter, At: time.Now(),
		})
		m.mu.Unlock()
		return
	}

	m.mu.Lock()
	msg, ok := m.messages[msgID]
	cardID := ""
	tenantID := ""
	if ok {
		msg.Deleted = true
		cardID = msg.CardID
		tenantID = msg.TenantID
		m.deletedByCard[cardID]++
		if m.activeByCard[cardID] == msgID {
			delete(m.activeByCard, cardID)
		}
	}
	m.calls = append(m.calls, ChatCall{
		Method: http.MethodDelete, Path: r.URL.Path, RendererTenant: rendererTenant, MessageID: msgID,
		CardID: cardID, TenantID: tenantID, StatusCode: http.StatusNoContent, At: time.Now(),
	})
	m.mu.Unlock()

	w.WriteHeader(http.StatusNoContent)
}

func (m *MockChatServer) recordCall(c ChatCall) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, c)
}

func writeMockJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		return
	}
}
