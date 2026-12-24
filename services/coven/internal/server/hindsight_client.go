package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/coven/internal/config"
)

const (
	hindsightSourceDiscord              = "discord"
	hindsightSourceEmail                = "email"
	hindsightSourceCalendar             = "calendar"
	hindsightSourceMemoryStore          = "memory_store"
	hindsightStatusRateLimited          = "rate_limited"
	hindsightStatusTerminalError        = "terminal_error"
	hindsightStatusRetryableError       = "retryable_error"
	defaultHindsightRateLimitDelay      = 30 * time.Second
	defaultHindsightLocalSaturatedDelay = 10 * time.Second
	maxHindsightErrorBodyBytes          = 2048
)

// HindsightRetainItem is one item sent to POST /v1/default/banks/{bank_id}/memories.
type HindsightRetainItem struct {
	Content    string   `json:"content"`
	Context    string   `json:"context,omitempty"`
	Timestamp  string   `json:"timestamp,omitempty"`
	DocumentID string   `json:"document_id"`
	Tags       []string `json:"tags,omitempty"`
}

// HindsightRetainRequest is the payload for HindsightRetainService.Retain and HindsightClient.Retain.
type HindsightRetainRequest struct {
	BaseURL         string                `json:"base_url,omitempty"`
	BankID          string                `json:"bank_id"`
	Source          string                `json:"source"`
	Items           []HindsightRetainItem `json:"items"`
	DocumentID      string                `json:"document_id,omitempty"`
	SendKeyBase     string                `json:"send_key_base,omitempty"`
	IdempotencyKey  string                `json:"idempotency_key,omitempty"`
	Attempt         int                   `json:"attempt,omitempty"`
	UpstreamAttempt int                   `json:"upstream_attempt,omitempty"`
}

// HindsightRetainKind classifies the outcome of a single synchronous Hindsight retain HTTP call.
type HindsightRetainKind string

const (
	HindsightRetainOK          HindsightRetainKind = "ok"
	HindsightRetainRateLimited HindsightRetainKind = "rate_limited"
	HindsightRetainTerminal    HindsightRetainKind = "terminal"
	HindsightRetainRetryable   HindsightRetainKind = "retryable"
)

// HindsightRetainResult describes the classified HTTP outcome of a retain request.
type HindsightRetainResult struct {
	Kind           HindsightRetainKind `json:"kind"`
	StatusCode     int                 `json:"status_code,omitempty"`
	LocalSaturated bool                `json:"local_saturated,omitempty"`
	RetryAfter     time.Duration       `json:"retry_after,omitempty"`
	Message        string              `json:"message,omitempty"`
	DurationMs     int64               `json:"duration_ms,omitempty"`
}

// HindsightClient executes synchronous memory retain calls against Hindsight.
type HindsightClient interface {
	Retain(ctx context.Context, bankID string, req HindsightRetainRequest) (HindsightRetainResult, error)
}

type hindsightAPIRequest struct {
	Items []HindsightRetainItem `json:"items"`
	Async bool                  `json:"async"`
}

// HTTPHindsightClient calls Hindsight's REST API over HTTP with synchronous retain (async: false).
type HTTPHindsightClient struct {
	mu             sync.Mutex
	baseURL        string
	maxConcurrency int
	inFlight       int
	httpClient     *http.Client
	now            func() time.Time
}

// NewHindsightClient constructs an HTTPHindsightClient backed by the caller-supplied client.
func NewHindsightClient(baseURL string, httpClient *http.Client) *HTTPHindsightClient {
	return &HTTPHindsightClient{
		baseURL:        strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		maxConcurrency: config.DefaultHindsightMaxConcurrency,
		httpClient:     tracing.Client(httpClient),
		now:            time.Now,
	}
}

// SetMaxConcurrency updates the local retain concurrency limit for subsequent calls.
func (c *HTTPHindsightClient) SetMaxConcurrency(limit int) {
	if limit <= 0 {
		limit = config.DefaultHindsightMaxConcurrency
	}
	c.mu.Lock()
	c.maxConcurrency = limit
	c.mu.Unlock()
}

func (c *HTTPHindsightClient) setBaseURLAndLimit(baseURL string, limit int) {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if limit <= 0 {
		limit = config.DefaultHindsightMaxConcurrency
	}
	c.mu.Lock()
	c.baseURL = trimmed
	c.maxConcurrency = limit
	c.mu.Unlock()
}

func (c *HTTPHindsightClient) effectiveBaseURL(override string) string {
	if base := strings.TrimRight(strings.TrimSpace(override), "/"); base != "" {
		return base
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.baseURL
}

func (c *HTTPHindsightClient) tryAcquire() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	limit := c.maxConcurrency
	if limit <= 0 {
		limit = config.DefaultHindsightMaxConcurrency
	}
	if c.inFlight >= limit {
		return false
	}
	c.inFlight++
	return true
}

func (c *HTTPHindsightClient) release() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.inFlight > 0 {
		c.inFlight--
	}
}

// Retain executes POST /v1/default/banks/{bank_id}/memories with async: false.
// Upstream 429 and 503 responses are returned as HindsightRetainRateLimited with parsed Retry-After
// (or defaultHindsightRateLimitDelay) and a nil error so Restate callers can schedule a delayed
// ServiceSend outside restate.Run without holding locks.
// Local concurrency saturation returns HindsightRetainRateLimited with LocalSaturated set and
// defaultHindsightLocalSaturatedDelay (no Retry-After header parsed) so callers retry with a short,
// widely jittered delay without advancing the upstream backoff counter.
// Other 4xx responses are returned as HindsightRetainTerminal, and other 5xx/network/timeout
// failures are returned as HindsightRetainRetryable.
func (c *HTTPHindsightClient) Retain(ctx context.Context, bankID string, req HindsightRetainRequest) (HindsightRetainResult, error) {
	baseURL := c.effectiveBaseURL(req.BaseURL)
	bankID = strings.TrimSpace(bankID)
	if baseURL == "" {
		return HindsightRetainResult{Kind: HindsightRetainTerminal, StatusCode: http.StatusBadRequest, Message: "hindsight base url is empty"},
			oops.In(errDomain).New("hindsight base url is empty")
	}
	if bankID == "" {
		return HindsightRetainResult{Kind: HindsightRetainTerminal, StatusCode: http.StatusBadRequest, Message: "hindsight bank_id is empty"},
			oops.In(errDomain).New("hindsight bank_id is empty")
	}
	if len(req.Items) == 0 {
		return HindsightRetainResult{Kind: HindsightRetainOK, StatusCode: http.StatusOK}, nil
	}

	payload := hindsightAPIRequest{
		Items: req.Items,
		Async: false,
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return HindsightRetainResult{Kind: HindsightRetainTerminal, StatusCode: http.StatusBadRequest, Message: "marshal retain payload failed"},
			oops.In(errDomain).With("bank_id", bankID).Wrapf(err, "marshal hindsight retain payload")
	}

	endpoint := baseURL + "/v1/default/banks/" + url.PathEscape(bankID) + "/memories"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return HindsightRetainResult{Kind: HindsightRetainTerminal, StatusCode: http.StatusBadRequest, Message: "build retain request failed"},
			oops.In(errDomain).With("bank_id", bankID).Wrapf(err, "build hindsight retain request")
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if key := strings.TrimSpace(req.IdempotencyKey); key != "" {
		httpReq.Header.Set("Idempotency-Key", key)
	}

	if !c.tryAcquire() {
		return HindsightRetainResult{
			Kind:           HindsightRetainRateLimited,
			LocalSaturated: true,
			RetryAfter:     defaultHindsightLocalSaturatedDelay,
			Message:        "local hindsight retain concurrency limit reached",
		}, nil
	}
	defer c.release()

	nowFn := c.now
	if nowFn == nil {
		nowFn = time.Now
	}
	start := nowFn()
	resp, err := c.httpClient.Do(httpReq)
	durationMs := max(int64(0), nowFn().Sub(start).Milliseconds())
	if err != nil {
		return HindsightRetainResult{
			Kind:       HindsightRetainRetryable,
			Message:    err.Error(),
			DurationMs: durationMs,
		}, oops.In(errDomain).With("bank_id", bankID).Wrapf(err, "hindsight retain request failed")
	}
	defer resp.Body.Close()

	respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, maxHindsightErrorBodyBytes))
	msg := strings.TrimSpace(string(respBody))
	if msg == "" && readErr != nil {
		msg = readErr.Error()
	}

	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return HindsightRetainResult{
			Kind:       HindsightRetainOK,
			StatusCode: resp.StatusCode,
			DurationMs: durationMs,
		}, nil
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable:
		retryAfter := parseRetryAfterHeader(resp.Header.Get("Retry-After"), nowFn())
		return HindsightRetainResult{
			Kind:       HindsightRetainRateLimited,
			StatusCode: resp.StatusCode,
			RetryAfter: retryAfter,
			Message:    msg,
			DurationMs: durationMs,
		}, nil
	case resp.StatusCode >= 400 && resp.StatusCode < 500:
		return HindsightRetainResult{
			Kind:       HindsightRetainTerminal,
			StatusCode: resp.StatusCode,
			Message:    msg,
			DurationMs: durationMs,
		}, oops.In(errDomain).With("bank_id", bankID, "status_code", resp.StatusCode).Errorf("hindsight retain rejected with HTTP %d: %s", resp.StatusCode, msg)
	default:
		return HindsightRetainResult{
			Kind:       HindsightRetainRetryable,
			StatusCode: resp.StatusCode,
			Message:    msg,
			DurationMs: durationMs,
		}, oops.In(errDomain).With("bank_id", bankID, "status_code", resp.StatusCode).Errorf("hindsight retain failed with HTTP %d: %s", resp.StatusCode, msg)
	}
}

// parseRetryAfterHeader parses an HTTP Retry-After header (delta seconds or HTTP-date),
// falling back to defaultHindsightRateLimitDelay when empty or unparseable.
func parseRetryAfterHeader(raw string, now time.Time) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultHindsightRateLimitDelay
	}
	if secs, err := strconv.Atoi(raw); err == nil {
		if secs <= 0 {
			return time.Second
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(raw); err == nil {
		d := t.Sub(now)
		if d <= 0 {
			return time.Second
		}
		return d
	}
	return defaultHindsightRateLimitDelay
}
