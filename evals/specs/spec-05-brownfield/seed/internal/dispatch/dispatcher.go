package dispatch

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"example.com/dockyard/internal/store"
)

// WebhookPayload is the JSON body POSTed to a tenant's callback_url.
type WebhookPayload struct {
	OrderID  string          `json:"order_id"`
	TenantID string          `json:"tenant_id"`
	Status   string          `json:"status"`
	Payload  json.RawMessage `json:"payload"`
}

// Dispatcher sends fulfillment webhooks to tenant callback URLs.
type Dispatcher struct {
	client *http.Client
}

// New creates a Dispatcher with a default HTTP client.
func New() *Dispatcher {
	return &Dispatcher{
		client: &http.Client{},
	}
}

// Send delivers the fulfillment webhook for order, retrying on non-2xx responses.
func (d *Dispatcher) Send(ctx context.Context, order store.Order) error {
	payload := order.Payload
	if len(payload) == 0 {
		payload = json.RawMessage(`{}`)
	}
	body, err := json.Marshal(WebhookPayload{
		OrderID:  order.ID,
		TenantID: order.TenantID,
		Status:   store.StatusFulfilled,
		Payload:  payload,
	})
	if err != nil {
		return fmt.Errorf("marshal webhook payload: %w", err)
	}

	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, order.CallbackURL, bytes.NewReader(body))
		if err != nil {
			return fmt.Errorf("build request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")

		resp, err := d.client.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return nil
			}
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}
