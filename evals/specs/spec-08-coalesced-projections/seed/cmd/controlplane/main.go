package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
)

type cardRecord struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenant_id"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	Version   int64     `json:"version"`
	MessageID string    `json:"message_id"`
	UpdatedAt time.Time `json:"updated_at"`
}

type upsertCardRequest struct {
	TenantID string `json:"tenant_id"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	Version  int64  `json:"version,omitempty"`
}

type server struct {
	pool *pgxpool.Pool
	nc   *nats.Conn
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	dbURL := os.Getenv("DATABASE_URL")
	natsURL := os.Getenv("NATS_URL")
	port := os.Getenv("HTTP_PORT")
	if port == "" {
		port = "8080"
	}

	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		log.Fatalf("connect postgres: %v", err)
	}
	defer pool.Close()

	if err := applySchema(ctx, pool); err != nil {
		log.Fatalf("apply schema: %v", err)
	}

	nc, err := nats.Connect(natsURL)
	if err != nil {
		log.Fatalf("connect nats: %v", err)
	}
	defer nc.Close()

	srv := &server{pool: pool, nc: nc}
	httpSrv := &http.Server{
		Addr:              ":" + port,
		Handler:           srv.routes(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
	}()

	log.Printf("beacon controlplane listening on :%s", port)
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("http server: %v", err)
	}
}

func applySchema(ctx context.Context, pool *pgxpool.Pool) error {
	ddl, err := os.ReadFile("schema.sql")
	if err != nil {
		return err
	}
	_, err = pool.Exec(ctx, string(ddl))
	return err
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("PUT /v1/cards/{id}", s.handlePutCard)
	mux.HandleFunc("GET /v1/cards/{id}", s.handleGetCard)
	return mux
}

func validateUpsertRequest(req upsertCardRequest) error {
	if req.TenantID == "" {
		return errors.New("tenant_id is required")
	}
	if req.Title == "" {
		return errors.New("title is required")
	}
	return nil
}

func (s *server) handlePutCard(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		id = uuid.NewString()
	}

	var req upsertCardRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if err := validateUpsertRequest(req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	var rec cardRecord
	err := s.pool.QueryRow(r.Context(), `
INSERT INTO status_cards (id, tenant_id, title, body, version, updated_at)
VALUES ($1, $2, $3, $4, CASE WHEN $5 > 0 THEN $5 ELSE 1 END, now())
ON CONFLICT (id) DO UPDATE SET
	tenant_id = EXCLUDED.tenant_id,
	title = EXCLUDED.title,
	body = EXCLUDED.body,
	version = CASE WHEN $5 > 0 THEN $5 ELSE status_cards.version + 1 END,
	updated_at = now()
RETURNING id, tenant_id, title, body, version, message_id, updated_at
`, id, req.TenantID, req.Title, req.Body, req.Version).Scan(
		&rec.ID, &rec.TenantID, &rec.Title, &rec.Body, &rec.Version, &rec.MessageID, &rec.UpdatedAt,
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	payload, _ := json.Marshal(rec)
	_ = s.nc.Publish("cards.update", payload)

	writeJSON(w, http.StatusOK, rec)
}

func (s *server) handleGetCard(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var rec cardRecord
	err := s.pool.QueryRow(r.Context(), `
SELECT id, tenant_id, title, body, version, message_id, updated_at
FROM status_cards WHERE id = $1
`, id).Scan(
		&rec.ID, &rec.TenantID, &rec.Title, &rec.Body, &rec.Version, &rec.MessageID, &rec.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
