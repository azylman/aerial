package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"example.com/dockyard/internal/cache"
	"example.com/dockyard/internal/store"
)

type memStore struct {
	mu     sync.Mutex
	orders map[string]store.Order
}

func newMemStore() *memStore {
	return &memStore{orders: make(map[string]store.Order)}
}

func (m *memStore) CreateOrder(_ context.Context, o store.Order) (store.Order, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	o.CreatedAt = now
	o.UpdatedAt = now
	m.orders[o.ID] = o
	return o, nil
}

func (m *memStore) GetOrder(_ context.Context, id string) (store.Order, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.orders[id]
	if !ok {
		return store.Order{}, store.ErrNotFound
	}
	return o, nil
}

func (m *memStore) CancelOrder(_ context.Context, id string) (store.Order, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.orders[id]
	if !ok {
		return store.Order{}, store.ErrNotFound
	}
	if o.Status == store.StatusFulfilled || o.Status == store.StatusFailed {
		return store.Order{}, store.ErrConflict
	}
	o.Status = store.StatusCancelled
	o.UpdatedAt = time.Now().UTC()
	m.orders[id] = o
	return o, nil
}

type noopOutbox struct {
	mu       sync.Mutex
	subjects []string
}

func (p *noopOutbox) Enqueue(_ context.Context, _, subject string, _ []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.subjects = append(p.subjects, subject)
	return nil
}

func TestAPIHappyPath(t *testing.T) {
	t.Parallel()

	ms := newMemStore()
	ob := &noopOutbox{}
	h := newHandler(ms, ob, cache.NewStatusCache(cache.DefaultTTL))

	// Health check
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /healthz = %d, want 200", rec.Code)
	}

	// Create order
	body := bytes.NewBufferString(`{"id":"ord-1","tenant_id":"tenant-a","callback_url":"http://example.com/hook","payload":{"sku":"abc"}}`)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/orders", body))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /v1/orders = %d, want 201", rec.Code)
	}

	var created store.Order
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal created order: %v", err)
	}
	if created.ID != "ord-1" || created.Status != store.StatusPending {
		t.Fatalf("unexpected created order: %+v", created)
	}

	// Get order
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/orders/ord-1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/orders/ord-1 = %d, want 200", rec.Code)
	}

	// Cancel order
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/orders/ord-1/cancel", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /v1/orders/ord-1/cancel = %d, want 200", rec.Code)
	}
	var cancelled store.Order
	if err := json.Unmarshal(rec.Body.Bytes(), &cancelled); err != nil {
		t.Fatalf("unmarshal cancelled order: %v", err)
	}
	if cancelled.Status != store.StatusCancelled {
		t.Fatalf("status = %q, want cancelled", cancelled.Status)
	}

	// Invalid request
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/orders", bytes.NewBufferString(`{"tenant_id":""}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("POST /v1/orders invalid = %d, want 400", rec.Code)
	}

	// Not found
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/orders/does-not-exist", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /v1/orders/does-not-exist = %d, want 404", rec.Code)
	}
}
