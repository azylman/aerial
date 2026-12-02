package dispatch

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"example.com/dockyard/internal/store"
)

func TestDispatcherSendSuccess(t *testing.T) {
	t.Parallel()

	var got WebhookPayload
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	d := New()
	err := d.Send(context.Background(), store.Order{
		ID:          "ord-1",
		TenantID:    "tenant-a",
		CallbackURL: srv.URL,
		Payload:     json.RawMessage(`{"item":"widget"}`),
	})
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if got.OrderID != "ord-1" || got.TenantID != "tenant-a" || got.Status != store.StatusFulfilled {
		t.Fatalf("unexpected webhook payload: %+v", got)
	}
}
