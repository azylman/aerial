package chaos

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

func (sr *suiteRunner) createSchedule(ctx context.Context, baseURL string, req scheduleReq) (scheduleResp, error) {
	var out scheduleResp
	if err := sr.doJSON(ctx, http.MethodPost, baseURL+"/v1/schedules", req, &out); err != nil {
		return scheduleResp{}, err
	}
	return out, nil
}

func (sr *suiteRunner) patchSchedule(ctx context.Context, baseURL, id string, patch map[string]any) error {
	return sr.doJSON(ctx, http.MethodPatch, baseURL+"/v1/schedules/"+id, patch, nil)
}

func (sr *suiteRunner) deleteSchedule(ctx context.Context, baseURL, id string) error {
	return sr.doJSON(ctx, http.MethodDelete, baseURL+"/v1/schedules/"+id, nil, nil)
}

func (sr *suiteRunner) getSchedule(ctx context.Context, baseURL, id string) (scheduleResp, error) {
	var out scheduleResp
	if err := sr.doJSON(ctx, http.MethodGet, baseURL+"/v1/schedules/"+id, nil, &out); err != nil {
		return scheduleResp{}, err
	}
	return out, nil
}

func (sr *suiteRunner) getScheduleRuns(ctx context.Context, baseURL, id string) ([]runRecord, error) {
	var out []runRecord
	if err := sr.doJSON(ctx, http.MethodGet, baseURL+"/v1/schedules/"+id+"/runs", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (sr *suiteRunner) createWatch(ctx context.Context, baseURL string, req watchReq) (watchResp, error) {
	var out watchResp
	if err := sr.doJSON(ctx, http.MethodPost, baseURL+"/v1/watches", req, &out); err != nil {
		return watchResp{}, err
	}
	return out, nil
}

func (sr *suiteRunner) deleteWatch(ctx context.Context, baseURL, id string) error {
	return sr.doJSON(ctx, http.MethodDelete, baseURL+"/v1/watches/"+id, nil, nil)
}

func (sr *suiteRunner) doJSON(ctx context.Context, method, targetURL string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set(headerContentType, mimeJSON)
	}
	resp, err := sr.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s returned %d: %s", method, targetURL, resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}
	if out != nil && len(respBytes) > 0 {
		if err := json.Unmarshal(respBytes, out); err != nil {
			return err
		}
	}
	return nil
}

func (sr *suiteRunner) publishBatch(ctx context.Context, subject, idPrefix, source, eventType string, count int) error {
	for i := range count {
		if err := sr.publishJSONEvent(ctx, subject, fmt.Sprintf("%s%d", idPrefix, i), source, eventType); err != nil {
			return err
		}
	}
	return nil
}

func (sr *suiteRunner) publishJSONEvent(ctx context.Context, subject, eventID, source, eventType string) error {
	env := eventEnvelope{
		EventID:    eventID,
		Source:     source,
		EventType:  eventType,
		OccurredAt: time.Now().UTC().Format(time.RFC3339Nano),
		Data:       map[string]any{"id": uuid.NewString()},
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return err
	}
	return sr.pub.Publish(ctx, subject, raw)
}

func (sr *suiteRunner) waitScheduleCompleted(ctx context.Context, baseURL, id string) error {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		got, err := sr.getSchedule(ctx, baseURL, id)
		if err == nil && got.Status == statusCompleted {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait schedule %s completed: %w", id, ctx.Err())
		case <-ticker.C:
		}
	}
}

func assertSingleExpectedOccurrence(expected map[string]struct{}, dels []Delivery) error {
	if err := assertSameIdempotencyKey(dels); err != nil {
		return err
	}
	occ := dels[0].OccurrenceID
	if _, ok := expected[occ]; !ok {
		return fmt.Errorf("unexpected occurrence_id %q", occ)
	}
	for i := 1; i < len(dels); i++ {
		if dels[i].OccurrenceID != occ {
			return fmt.Errorf("occurrence_id mismatch: %q vs %q", occ, dels[i].OccurrenceID)
		}
	}
	return nil
}

func assertSameIdempotencyKey(dels []Delivery) error {
	if len(dels) == 0 {
		return errors.New("no deliveries recorded")
	}
	first := dels[0].IdempotencyKey
	if first == "" {
		return errors.New("empty Idempotency-Key header")
	}
	for i := 1; i < len(dels); i++ {
		if dels[i].IdempotencyKey != first {
			return fmt.Errorf("Idempotency-Key mismatch: %q vs %q", first, dels[i].IdempotencyKey)
		}
	}
	return nil
}

func uniqueOccurrences(dels []Delivery) int {
	seen := make(map[string]struct{}, len(dels))
	for _, d := range dels {
		seen[d.OccurrenceID] = struct{}{}
	}
	return len(seen)
}

func assertNoOccurrenceRetries(dels []Delivery) error {
	seen := make(map[string]int, len(dels))
	for _, d := range dels {
		occ := d.OccurrenceID
		if occ == "" {
			occ = d.IdempotencyKey
		}
		seen[occ]++
		if seen[occ] > 1 {
			return fmt.Errorf("terminal 400 occurrence %q retried %d times", occ, seen[occ])
		}
	}
	return nil
}

func deliveryTriggerID(d Delivery) string    { return d.TriggerID }
func deliveryOccurrenceID(d Delivery) string { return d.OccurrenceID }

func verifyC8Schedules(expected map[string]struct{}, dels []Delivery) error {
	return verifyExpectedDeliveries(expected, dels, deliveryTriggerID, "schedule")
}

func verifyExpectedDeliveries(expected map[string]struct{}, dels []Delivery, idFn func(Delivery) string, label string) error {
	keyByID := make(map[string]string, len(expected))
	for _, d := range dels {
		id := idFn(d)
		if _, ok := expected[id]; !ok {
			return fmt.Errorf("unexpected %s delivery %q", label, id)
		}
		if d.IdempotencyKey == "" {
			return fmt.Errorf("empty Idempotency-Key for %s %q", label, id)
		}
		if prev, seen := keyByID[id]; seen && prev != d.IdempotencyKey {
			return fmt.Errorf("%s %q fired under multiple unique schedule keys (%q vs %q)", label, id, prev, d.IdempotencyKey)
		}
		keyByID[id] = d.IdempotencyKey
	}
	if len(keyByID) != len(expected) {
		return fmt.Errorf("expected %d created %ss delivered, got %d", len(expected), label, len(keyByID))
	}
	return nil
}
