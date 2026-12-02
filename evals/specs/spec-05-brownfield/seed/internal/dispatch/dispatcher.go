package dispatch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"

	"example.com/dockyard/internal/store"
)

// ErrPermanentFailure indicates a non-retriable webhook rejection.
var ErrPermanentFailure = errors.New("permanent webhook failure")

// WebhookPayload is the JSON body POSTed to a tenant's callback_url.
type WebhookPayload struct {
	OrderID  string          `json:"order_id"`
	TenantID string          `json:"tenant_id"`
	Status   string          `json:"status"`
	Payload  json.RawMessage `json:"payload"`
}

// Dispatcher sends fulfillment webhooks to tenant callback URLs.
type Dispatcher struct {
	client      *http.Client
	maxAttempts int
	baseBackoff time.Duration
}

// New creates a Dispatcher with a default HTTP client and retry policy.
func New() *Dispatcher {
	return &Dispatcher{
		client:      &http.Client{Timeout: 0},
		maxAttempts: 8,
		baseBackoff: 100 * time.Millisecond,
	}
}

// Send delivers the fulfillment webhook for order, retrying transient failures.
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

	var lastErr error
	for attempt := 1; attempt <= d.maxAttempts; attempt++ {
		idempotencyKey := uuid.NewString()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, order.CallbackURL, bytes.NewReader(body))
		if err != nil {
			return fmt.Errorf("build request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", idempotencyKey)

		wait := d.baseBackoff * time.Duration(attempt)
		resp, err := d.client.Do(req)
		if err != nil {
			lastErr = err
		} else {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()

			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return nil
			}
			if !isRetryableStatus(resp.StatusCode) {
				return fmt.Errorf("%w: status %d", ErrPermanentFailure, resp.StatusCode)
			}
			if resp.StatusCode == http.StatusTooManyRequests {
				if retryWait, ok := parseRetryAfter(resp.Header.Get("Retry-After")); ok {
					wait = retryWait
				}
			}
			lastErr = fmt.Errorf("webhook returned status %d", resp.StatusCode)
		}

		if attempt == d.maxAttempts {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
	return fmt.Errorf("webhook delivery exhausted after %d attempts: %w", d.maxAttempts, lastErr)
}

func isRetryableStatus(code int) bool {
	if code == http.StatusUnprocessableEntity {
		return false
	}
	return code >= 400
}

func parseRetryAfter(raw string) (time.Duration, bool) {
	if raw == "" {
		return 0, false
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, false
	}
	return d, true
}
