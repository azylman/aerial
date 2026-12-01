package chaos

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	spec02 "github.com/azylman/aerial/evals/spec02/chaos"
)

// FaultRule configures scripted fault behavior for a callback path.
type FaultRule = spec02.FaultRule

// DispatchPayload matches Crucible's outbound step dispatch webhook JSON contract.
type DispatchPayload struct {
	DispatchID     string          `json:"dispatch_id"`
	ReleaseID      string          `json:"release_id"`
	StepID         string          `json:"step_id"`
	Repo           string          `json:"repo"`
	Kind           string          `json:"kind"`
	AttemptContext json.RawMessage `json:"attempt_context,omitempty"`
	Payload        json.RawMessage `json:"payload,omitempty"`
}

// DispatchRecord records a single HTTP POST step dispatch received by CallbackServer.
type DispatchRecord struct {
	ReceivedAt     time.Time       `json:"received_at"`
	CancelledAt    time.Time       `json:"cancelled_at,omitempty"`
	Path           string          `json:"path"`
	IdempotencyKey string          `json:"idempotency_key"`
	Payload        DispatchPayload `json:"payload"`
	ResponseStatus int             `json:"response_status"`
}

// StatusCardStep represents a single step entry inside a Crucible status card snapshot.
type StatusCardStep struct {
	ID     string `json:"id"`
	Repo   string `json:"repo"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
}

// StatusCardPayload matches Crucible's live status card webhook JSON contract.
type StatusCardPayload struct {
	ReleaseID string           `json:"release_id"`
	Status    string           `json:"status"`
	Steps     []StatusCardStep `json:"steps"`
	Sequence  int64            `json:"sequence,omitempty"`
	Archived  bool             `json:"archived"`
}

// StatusCardRecord records a single HTTP POST status card update received by CallbackServer.
type StatusCardRecord struct {
	ReceivedAt     time.Time         `json:"received_at"`
	Path           string            `json:"path"`
	Headers        http.Header       `json:"headers,omitempty"`
	Payload        StatusCardPayload `json:"payload"`
	ResponseStatus int               `json:"response_status"`
}

// CallbackServer wraps the spec02 fault-injecting webhook receiver to decode Crucible
// step dispatches and live status card updates.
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

// SetRule configures a FaultRule for the given URL path (e.g. "/cb/step-a" or "/status/rel-1").
func (cs *CallbackServer) SetRule(path string, rule FaultRule) {
	cs.inner.SetRule(path, rule)
}

// ClearRule removes any FaultRule configured for the given URL path.
func (cs *CallbackServer) ClearRule(path string) {
	cs.inner.ClearRule(path)
}

// Attempts returns all request attempts received for path (including held/hung/cancelled),
// or all paths if path is empty.
func (cs *CallbackServer) Attempts(path string) []DispatchRecord {
	raw := cs.inner.Attempts(path)
	out := make([]DispatchRecord, 0, len(raw))
	for _, r := range raw {
		out = append(out, decodeDispatchRecord(r))
	}
	return out
}

// Dispatches returns all completed step dispatches recorded for path, or all paths if empty.
func (cs *CallbackServer) Dispatches(path string) []DispatchRecord {
	raw := cs.inner.Dispatches(path)
	out := make([]DispatchRecord, 0, len(raw))
	for _, r := range raw {
		if _, isCard := decodeStatusCardRecord(r); isCard {
			rec := decodeDispatchRecord(r)
			if rec.Payload.DispatchID == "" && rec.Payload.StepID == "" {
				continue
			}
		}
		out = append(out, decodeDispatchRecord(r))
	}
	return out
}

// StatusCards returns all completed status card updates recorded for path, or all paths if empty.
func (cs *CallbackServer) StatusCards(path string) []StatusCardRecord {
	raw := cs.inner.Dispatches(path)
	out := make([]StatusCardRecord, 0, len(raw))
	for _, r := range raw {
		if card, ok := decodeStatusCardRecord(r); ok {
			out = append(out, card)
		}
	}
	return out
}

// WaitForDispatches blocks until at least count dispatches are recorded for path or ctx expires.
func (cs *CallbackServer) WaitForDispatches(ctx context.Context, path string, count int) ([]DispatchRecord, error) {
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
func (cs *CallbackServer) WaitForDispatchesQuiet(ctx context.Context, path string, count int, quiet time.Duration) ([]DispatchRecord, error) {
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

// WaitForUniqueDispatches blocks until at least uniqueCount distinct non-empty Idempotency-Key
// values are recorded for path (plus a settling window) or ctx expires.
func (cs *CallbackServer) WaitForUniqueDispatches(ctx context.Context, path string, uniqueCount int, settle time.Duration) ([]DispatchRecord, error) {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		recs := cs.Dispatches(path)
		seen := make(map[string]struct{}, uniqueCount)
		for _, rec := range recs {
			if rec.IdempotencyKey != "" {
				seen[rec.IdempotencyKey] = struct{}{}
			}
		}
		if len(seen) >= uniqueCount {
			break
		}
		select {
		case <-ctx.Done():
			return recs, ctx.Err()
		case <-ticker.C:
		}
	}
	timer := time.NewTimer(settle)
	defer timer.Stop()
	select {
	case <-timer.C:
		return cs.Dispatches(path), nil
	case <-ctx.Done():
		return cs.Dispatches(path), ctx.Err()
	}
}

// WaitForStatusCard blocks until a recorded status card for path satisfies match (or any card if match is nil),
// returning the first matching record or ctx.Err().
func (cs *CallbackServer) WaitForStatusCard(ctx context.Context, path string, match func(StatusCardRecord) bool) (StatusCardRecord, error) {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		for _, card := range cs.StatusCards(path) {
			if match == nil || match(card) {
				return card, nil
			}
		}
		select {
		case <-ctx.Done():
			return StatusCardRecord{}, ctx.Err()
		case <-ticker.C:
		}
	}
}

func decodeDispatchRecord(r spec02.DispatchRecord) DispatchRecord {
	var payload DispatchPayload
	if err := json.Unmarshal(r.RawBody, &payload); err != nil {
		payload = DispatchPayload{}
	}
	return DispatchRecord{
		ReceivedAt:     r.ReceivedAt,
		CancelledAt:    r.CancelledAt,
		Path:           r.Path,
		IdempotencyKey: r.IdempotencyKey,
		Payload:        payload,
		ResponseStatus: r.ResponseStatus,
	}
}

func decodeStatusCardRecord(r spec02.DispatchRecord) (StatusCardRecord, bool) {
	var payload StatusCardPayload
	if err := json.Unmarshal(r.RawBody, &payload); err != nil {
		return StatusCardRecord{}, false
	}
	if payload.Status == "" && len(payload.Steps) == 0 && !payload.Archived {
		return StatusCardRecord{}, false
	}
	return StatusCardRecord{
		ReceivedAt:     r.ReceivedAt,
		Path:           r.Path,
		Headers:        r.Headers,
		Payload:        payload,
		ResponseStatus: r.ResponseStatus,
	}, true
}
