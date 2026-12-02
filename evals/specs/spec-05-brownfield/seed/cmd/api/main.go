package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/dockyard/internal/events"
	"example.com/dockyard/internal/store"
)

type OrderStore interface {
	CreateOrder(ctx context.Context, o store.Order) (store.Order, error)
	GetOrder(ctx context.Context, id string) (store.Order, error)
	CancelOrder(ctx context.Context, id string) (store.Order, error)
}

type EventPublisher interface {
	Publish(subject string, data []byte) error
}

type natsPublisher struct {
	nc *nats.Conn
}

func (p *natsPublisher) Publish(subject string, data []byte) error {
	go func() {
		_ = p.nc.Publish(subject, data)
	}()
	return nil
}

type createOrderRequest struct {
	ID          string          `json:"id"`
	TenantID    string          `json:"tenant_id"`
	CallbackURL string          `json:"callback_url"`
	Payload     json.RawMessage `json:"payload"`
}

type apiServer struct {
	store OrderStore
	pub   EventPublisher
}

func newHandler(s OrderStore, pub EventPublisher) http.Handler {
	srv := &apiServer{store: s, pub: pub}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", srv.handleHealthz)
	mux.HandleFunc("POST /v1/orders", srv.handleCreateOrder)
	mux.HandleFunc("GET /v1/orders/{id}", srv.handleGetOrder)
	mux.HandleFunc("POST /v1/orders/{id}/cancel", srv.handleCancelOrder)
	return mux
}

func (s *apiServer) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *apiServer) handleCreateOrder(w http.ResponseWriter, r *http.Request) {
	var req createOrderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if strings.TrimSpace(req.TenantID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "tenant_id is required"})
		return
	}
	if !isValidHTTPURL(req.CallbackURL) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid callback_url is required"})
		return
	}
	if strings.TrimSpace(req.ID) == "" {
		req.ID = uuid.NewString()
	}
	if len(req.Payload) == 0 {
		req.Payload = json.RawMessage(`{}`)
	}

	order, err := s.store.CreateOrder(r.Context(), store.Order{
		ID:          req.ID,
		TenantID:    req.TenantID,
		Status:      store.StatusPending,
		CallbackURL: req.CallbackURL,
		Payload:     req.Payload,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	evt := events.OrderEvent{
		EventID:    uuid.NewString(),
		OrderID:    order.ID,
		TenantID:   order.TenantID,
		EventType:  events.EventTypeCreated,
		OccurredAt: time.Now().UTC(),
	}
	if data, err := json.Marshal(evt); err == nil {
		_ = s.pub.Publish(events.Subject(order.TenantID, events.EventTypeCreated), data)
	}

	writeJSON(w, http.StatusCreated, order)
}

func (s *apiServer) handleGetOrder(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	order, err := s.store.GetOrder(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "order not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, order)
}

func (s *apiServer) handleCancelOrder(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	order, err := s.store.CancelOrder(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "order not found"})
		return
	}
	if errors.Is(err, store.ErrConflict) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "order already terminal"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	evt := events.OrderEvent{
		EventID:    uuid.NewString(),
		OrderID:    order.ID,
		TenantID:   order.TenantID,
		EventType:  events.EventTypeCancelled,
		OccurredAt: time.Now().UTC(),
	}
	if data, err := json.Marshal(evt); err == nil {
		_ = s.pub.Publish(events.Subject(order.TenantID, events.EventTypeCancelled), data)
	}

	writeJSON(w, http.StatusOK, order)
}

func isValidHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func main() {
	dbURL := os.Getenv("DATABASE_URL")
	natsURL := os.Getenv("NATS_URL")
	httpPort := os.Getenv("HTTP_PORT")
	if httpPort == "" {
		httpPort = "8080"
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		log.Fatalf("connect postgres: %v", err)
	}
	defer pool.Close()

	st := store.New(pool)
	if err := st.EnsureSchema(ctx); err != nil {
		log.Fatalf("ensure schema: %v", err)
	}

	nc, err := nats.Connect(natsURL)
	if err != nil {
		log.Fatalf("connect nats: %v", err)
	}
	defer nc.Close()

	js, err := jetstream.New(nc)
	if err != nil {
		log.Fatalf("init jetstream: %v", err)
	}
	if err := events.EnsureStream(ctx, js); err != nil {
		log.Fatalf("ensure stream: %v", err)
	}

	addr := ":" + httpPort
	log.Printf("dockyard api listening on %s", addr)
	if err := http.ListenAndServe(addr, newHandler(st, &natsPublisher{nc: nc})); err != nil {
		log.Fatalf("http server: %v", err)
	}
}
