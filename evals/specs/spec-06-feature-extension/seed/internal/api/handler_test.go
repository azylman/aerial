package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"example.com/ledgerline/internal/store"
)

type fakeStore struct {
	mu           sync.Mutex
	accounts     map[string]store.Account
	transactions map[string]store.Transaction
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		accounts:     make(map[string]store.Account),
		transactions: make(map[string]store.Transaction),
	}
}

func (f *fakeStore) CreateAccount(_ context.Context, a store.Account) (store.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, exists := f.accounts[a.ID]; exists {
		return store.Account{}, store.ErrConflict
	}
	a.BalanceCents = 0
	a.CreatedAt = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	f.accounts[a.ID] = a
	return a, nil
}

func (f *fakeStore) GetAccount(_ context.Context, id string) (store.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.accounts[id]
	if !ok {
		return store.Account{}, store.ErrNotFound
	}
	return a, nil
}

func (f *fakeStore) CreateTransaction(_ context.Context, tx store.Transaction) (store.Transaction, error) {
	delta, err := store.BalanceDelta(tx.Type, tx.AmountCents)
	if err != nil {
		return store.Transaction{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, exists := f.transactions[tx.ID]; exists {
		return store.Transaction{}, store.ErrConflict
	}
	acct, ok := f.accounts[tx.AccountID]
	if !ok || acct.TenantID != tx.TenantID {
		return store.Transaction{}, store.ErrNotFound
	}
	acct.BalanceCents += delta
	f.accounts[tx.AccountID] = acct
	tx.CreatedAt = time.Date(2026, 12, 1, 12, 1, 0, 0, time.UTC)
	f.transactions[tx.ID] = tx
	return tx, nil
}

func (f *fakeStore) GetTransaction(_ context.Context, id string) (store.Transaction, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	tx, ok := f.transactions[id]
	if !ok {
		return store.Transaction{}, store.ErrNotFound
	}
	return tx, nil
}

func TestHealthz(t *testing.T) {
	t.Parallel()
	h := NewHandler(newFakeStore())

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

func TestAccountsAndTransactionsFlow(t *testing.T) {
	t.Parallel()
	h := NewHandler(newFakeStore())

	// Create account
	acctBody := `{"id":"acct-1","tenant_id":"tenant-a","currency":"USD"}`
	req := httptest.NewRequest(http.MethodPost, "/v1/accounts", bytes.NewBufferString(acctBody))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create account status = %d, want 201 (%s)", rec.Code, rec.Body.String())
	}

	// Credit transaction
	txBody := `{"id":"tx-1","account_id":"acct-1","tenant_id":"tenant-a","amount_cents":5000,"type":"credit"}`
	req = httptest.NewRequest(http.MethodPost, "/v1/transactions", bytes.NewBufferString(txBody))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create credit status = %d, want 201 (%s)", rec.Code, rec.Body.String())
	}

	// Debit transaction
	debitBody := `{"id":"tx-2","account_id":"acct-1","tenant_id":"tenant-a","amount_cents":1200,"type":"debit"}`
	req = httptest.NewRequest(http.MethodPost, "/v1/transactions", bytes.NewBufferString(debitBody))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create debit status = %d, want 201 (%s)", rec.Code, rec.Body.String())
	}

	// Verify updated account balance
	req = httptest.NewRequest(http.MethodGet, "/v1/accounts/acct-1", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("get account status = %d, want 200", rec.Code)
	}
	var acct store.Account
	if err := json.Unmarshal(rec.Body.Bytes(), &acct); err != nil {
		t.Fatalf("decode account: %v", err)
	}
	if acct.BalanceCents != 3800 {
		t.Fatalf("balance_cents = %d, want 3800", acct.BalanceCents)
	}

	// Verify get transaction
	req = httptest.NewRequest(http.MethodGet, "/v1/transactions/tx-1", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("get transaction status = %d, want 200", rec.Code)
	}
}

func TestValidationAndNotFound(t *testing.T) {
	t.Parallel()
	h := NewHandler(newFakeStore())

	cases := []struct {
		name   string
		method string
		path   string
		body   string
		want   int
	}{
		{name: "account invalid json", method: http.MethodPost, path: "/v1/accounts", body: "{bad", want: http.StatusBadRequest},
		{name: "account missing tenant", method: http.MethodPost, path: "/v1/accounts", body: `{"currency":"USD"}`, want: http.StatusBadRequest},
		{name: "account missing currency", method: http.MethodPost, path: "/v1/accounts", body: `{"tenant_id":"t1"}`, want: http.StatusBadRequest},
		{name: "account not found", method: http.MethodGet, path: "/v1/accounts/missing", want: http.StatusNotFound},
		{name: "tx invalid type", method: http.MethodPost, path: "/v1/transactions", body: `{"account_id":"a1","tenant_id":"t1","amount_cents":100,"type":"wire"}`, want: http.StatusBadRequest},
		{name: "tx non-positive amount", method: http.MethodPost, path: "/v1/transactions", body: `{"account_id":"a1","tenant_id":"t1","amount_cents":0,"type":"credit"}`, want: http.StatusBadRequest},
		{name: "tx missing account", method: http.MethodPost, path: "/v1/transactions", body: `{"account_id":"missing","tenant_id":"t1","amount_cents":100,"type":"credit"}`, want: http.StatusNotFound},
		{name: "tx not found", method: http.MethodGet, path: "/v1/transactions/missing", want: http.StatusNotFound},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestDuplicateIDsReturnConflict(t *testing.T) {
	t.Parallel()
	h := NewHandler(newFakeStore())

	acctBody := `{"id":"acct-dup","tenant_id":"tenant-a","currency":"USD"}`
	req := httptest.NewRequest(http.MethodPost, "/v1/accounts", bytes.NewBufferString(acctBody))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("first create account status = %d, want 201", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/v1/accounts", bytes.NewBufferString(acctBody))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate create account status = %d, want 409 (%s)", rec.Code, rec.Body.String())
	}

	txBody := `{"id":"tx-dup","account_id":"acct-dup","tenant_id":"tenant-a","amount_cents":500,"type":"credit"}`
	req = httptest.NewRequest(http.MethodPost, "/v1/transactions", bytes.NewBufferString(txBody))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("first create tx status = %d, want 201", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/v1/transactions", bytes.NewBufferString(txBody))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate create tx status = %d, want 409 (%s)", rec.Code, rec.Body.String())
	}

	// Verify duplicate transaction left account balance unchanged.
	req = httptest.NewRequest(http.MethodGet, "/v1/accounts/acct-dup", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("get account status = %d, want 200", rec.Code)
	}
	var acct store.Account
	if err := json.Unmarshal(rec.Body.Bytes(), &acct); err != nil {
		t.Fatalf("decode account: %v", err)
	}
	if acct.BalanceCents != 500 {
		t.Fatalf("balance_cents = %d, want 500", acct.BalanceCents)
	}
}
