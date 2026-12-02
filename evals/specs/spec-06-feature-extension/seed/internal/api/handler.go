package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"example.com/ledgerline/internal/store"
)

// LedgerStore defines the persistence operations required by the HTTP API.
type LedgerStore interface {
	CreateAccount(ctx context.Context, a store.Account) (store.Account, error)
	GetAccount(ctx context.Context, id string) (store.Account, error)
	CreateTransaction(ctx context.Context, tx store.Transaction) (store.Transaction, error)
	GetTransaction(ctx context.Context, id string) (store.Transaction, error)
}

type createAccountRequest struct {
	ID       string `json:"id"`
	TenantID string `json:"tenant_id"`
	Currency string `json:"currency"`
}

type createTransactionRequest struct {
	ID          string `json:"id"`
	AccountID   string `json:"account_id"`
	TenantID    string `json:"tenant_id"`
	AmountCents int64  `json:"amount_cents"`
	Type        string `json:"type"`
}

type server struct {
	store LedgerStore
}

// NewHandler constructs the HTTP router for Ledgerline's API endpoints.
func NewHandler(s LedgerStore) http.Handler {
	srv := &server{store: s}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", srv.handleHealthz)
	mux.HandleFunc("POST /v1/accounts", srv.handleCreateAccount)
	mux.HandleFunc("GET /v1/accounts/{id}", srv.handleGetAccount)
	mux.HandleFunc("POST /v1/transactions", srv.handleCreateTransaction)
	mux.HandleFunc("GET /v1/transactions/{id}", srv.handleGetTransaction)
	return mux
}

func (s *server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *server) handleCreateAccount(w http.ResponseWriter, r *http.Request) {
	var req createAccountRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	req.TenantID = strings.TrimSpace(req.TenantID)
	req.Currency = strings.TrimSpace(req.Currency)
	if req.TenantID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "tenant_id is required"})
		return
	}
	if req.Currency == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "currency is required"})
		return
	}
	req.ID = strings.TrimSpace(req.ID)
	if req.ID == "" {
		req.ID = uuid.NewString()
	}

	acct, err := s.store.CreateAccount(r.Context(), store.Account{
		ID:       req.ID,
		TenantID: req.TenantID,
		Currency: req.Currency,
	})
	if errors.Is(err, store.ErrConflict) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "account already exists"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, acct)
}

func (s *server) handleGetAccount(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	acct, err := s.store.GetAccount(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "account not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, acct)
}

func (s *server) handleCreateTransaction(w http.ResponseWriter, r *http.Request) {
	var req createTransactionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	req.AccountID = strings.TrimSpace(req.AccountID)
	req.TenantID = strings.TrimSpace(req.TenantID)
	req.Type = strings.TrimSpace(req.Type)
	if req.AccountID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "account_id is required"})
		return
	}
	if req.TenantID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "tenant_id is required"})
		return
	}
	if _, err := store.BalanceDelta(req.Type, req.AmountCents); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	req.ID = strings.TrimSpace(req.ID)
	if req.ID == "" {
		req.ID = uuid.NewString()
	}

	txRecord, err := s.store.CreateTransaction(r.Context(), store.Transaction{
		ID:          req.ID,
		AccountID:   req.AccountID,
		TenantID:    req.TenantID,
		AmountCents: req.AmountCents,
		Type:        req.Type,
	})
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "account not found"})
		return
	}
	if errors.Is(err, store.ErrConflict) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "transaction already exists"})
		return
	}
	if errors.Is(err, store.ErrInvalid) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, txRecord)
}

func (s *server) handleGetTransaction(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	txRecord, err := s.store.GetTransaction(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "transaction not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, txRecord)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
