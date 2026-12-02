package chaos

import (
	"context"
	"encoding/json"
	"time"

	spec02 "github.com/azylman/aerial/evals/spec02/chaos"
)

// FaultRule configures scripted fault behavior for a callback path.
type FaultRule = spec02.FaultRule

// WebhookPayload decodes Ledgerline outbound payout destination and subscription webhook JSON payloads.
type WebhookPayload struct {
	EventID    string          `json:"event_id,omitempty"`
	EventType  string          `json:"event_type,omitempty"`
	PayoutID   string          `json:"payout_id,omitempty"`
	TenantID   string          `json:"tenant_id,omitempty"`
	Status     string          `json:"status,omitempty"`
	TotalCents int64           `json:"total_cents,omitempty"`
	Data       json.RawMessage `json:"data,omitempty"`
}

// WebhookRecord records a single HTTP POST webhook received by CallbackServer.
type WebhookRecord struct {
	ReceivedAt     time.Time      `json:"received_at"`
	CancelledAt    time.Time      `json:"cancelled_at,omitempty"`
	Path           string         `json:"path"`
	IdempotencyKey string         `json:"idempotency_key"`
	Payload        WebhookPayload `json:"payload"`
	RawBody        []byte         `json:"raw_body,omitempty"`
	ContentType    string         `json:"content_type,omitempty"`
	ResponseStatus int            `json:"response_status"`
}

// CallbackServer wraps the spec02 fault-injecting webhook receiver for Ledgerline webhooks.
type CallbackServer struct {
	inner *spec02.CallbackServer
}

// NewCallbackServer starts an HTTP callback server bound to an ephemeral loopback port.
func NewCallbackServer(ctx context.Context) (*CallbackServer, error) {
	inner, err := spec02.NewCallbackServer(ctx)
	if err != nil {
		return nil, err
	}
	return &CallbackServer{inner: inner}, nil
}

// URL returns the base HTTP URL of the callback server.
func (cs *CallbackServer) URL() string {
	return cs.inner.URL()
}

// Close shuts down the callback server.
func (cs *CallbackServer) Close() error {
	return cs.inner.Close()
}

// SetRule configures a FaultRule for the given URL path (e.g. "/f2/payout-1").
func (cs *CallbackServer) SetRule(path string, rule FaultRule) {
	cs.inner.SetRule(path, rule)
}

// ClearRule removes any FaultRule configured for the given URL path.
func (cs *CallbackServer) ClearRule(path string) {
	cs.inner.ClearRule(path)
}

// Attempts returns all request attempts received for path (including held/hung/cancelled),
// or all paths if path is empty.
func (cs *CallbackServer) Attempts(path string) []WebhookRecord {
	raw := cs.inner.Attempts(path)
	out := make([]WebhookRecord, 0, len(raw))
	for _, r := range raw {
		out = append(out, decodeWebhookRecord(r))
	}
	return out
}

// Dispatches returns all completed webhook dispatches recorded for path, or all paths if empty.
func (cs *CallbackServer) Dispatches(path string) []WebhookRecord {
	raw := cs.inner.Dispatches(path)
	out := make([]WebhookRecord, 0, len(raw))
	for _, r := range raw {
		out = append(out, decodeWebhookRecord(r))
	}
	return out
}

// WaitForDispatches blocks until at least count dispatches are recorded for path or ctx expires.
func (cs *CallbackServer) WaitForDispatches(ctx context.Context, path string, count int) ([]WebhookRecord, error) {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		recs := cs.Dispatches(path)
		if len(recs) >= count {
			return recs, nil
		}
		select {
		case <-ctx.Done():
			return recs, ctx.Err()
		case <-ticker.C:
		}
	}
}

// WaitForDispatchesQuiet waits for at least count dispatches on path, then waits a quiet period
// and returns all recorded dispatches for path.
func (cs *CallbackServer) WaitForDispatchesQuiet(ctx context.Context, path string, count int, quiet time.Duration) ([]WebhookRecord, error) {
	recs, err := cs.WaitForDispatches(ctx, path, count)
	if err != nil {
		return recs, err
	}
	timer := time.NewTimer(quiet)
	defer timer.Stop()
	select {
	case <-timer.C:
		return cs.Dispatches(path), nil
	case <-ctx.Done():
		return cs.Dispatches(path), ctx.Err()
	}
}

func decodeWebhookRecord(r spec02.DispatchRecord) WebhookRecord {
	var payload WebhookPayload
	if err := json.Unmarshal(r.RawBody, &payload); err != nil {
		payload = WebhookPayload{}
	}
	return WebhookRecord{
		ReceivedAt:     r.ReceivedAt,
		CancelledAt:    r.CancelledAt,
		Path:           r.Path,
		IdempotencyKey: r.IdempotencyKey,
		Payload:        payload,
		RawBody:        r.RawBody,
		ContentType:    r.Headers.Get("Content-Type"),
		ResponseStatus: r.ResponseStatus,
	}
}
