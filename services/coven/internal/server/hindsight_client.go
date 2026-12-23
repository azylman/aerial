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
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/coven/internal/config"
)

const (
	hindsightSourceDiscord         = "discord"
	hindsightSourceEmail           = "email"
	hindsightSourceCalendar        = "calendar"
	hindsightStatusRateLimited     = "rate_limited"
	hindsightStatusTerminalError   = "terminal_error"
	hindsightStatusRetryableError  = "retryable_error"
	defaultHindsightRateLimitDelay = 30 * time.Second
	maxHindsightErrorBodyBytes     = 2048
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
	BaseURL        string                `json:"base_url,omitempty"`
	BankID         string                `json:"bank_id"`
	Source         string                `json:"source"`
	Items          []HindsightRetainItem `json:"items"`
	DocumentID     string                `json:"document_id,omitempty"`
	SendKeyBase    string                `json:"send_key_base,omitempty"`
	IdempotencyKey string                `json:"idempotency_key,omitempty"`
	Attempt        int                   `json:"attempt,omitempty"`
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
	Kind       HindsightRetainKind `json:"kind"`
	StatusCode int                 `json:"status_code,omitempty"`
	RetryAfter time.Duration       `json:"retry_after,omitempty"`
	Message    string              `json:"message,omitempty"`
	DurationMs int64               `json:"duration_ms,omitempty"`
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
	baseURL    string
	httpClient *http.Client
	now        func() time.Time
}

// NewHindsightClient constructs an HTTPHindsightClient with explicit transport and timeout.
func NewHindsightClient(baseURL string, httpClient *http.Client, timeout time.Duration) *HTTPHindsightClient {
	if timeout <= 0 {
		timeout = config.DefaultHindsightTimeoutSeconds * time.Second
	}
	if httpClient == nil {
		httpClient = &http.Client{
			Transport: http.DefaultTransport,
			Timeout:   timeout,
		}
	}
	return &HTTPHindsightClient{
		baseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		httpClient: tracing.Client(httpClient),
		now:        time.Now,
	}
}

// Retain executes POST /v1/default/banks/{bank_id}/memories with async: false.
// 429 is returned as HindsightRetainRateLimited with parsed Retry-After and a nil error so
// Restate callers can schedule a delayed ServiceSend outside restate.Run without holding locks.
// Other 4xx responses are returned as HindsightRetainTerminal, and 5xx/network/timeout failures
// are returned as HindsightRetainRetryable.
func (c *HTTPHindsightClient) Retain(ctx context.Context, bankID string, req HindsightRetainRequest) (HindsightRetainResult, error) {
	if c == nil || c.httpClient == nil {
		return HindsightRetainResult{Kind: HindsightRetainTerminal, StatusCode: http.StatusBadRequest, Message: "hindsight client is nil"},
			oops.In(errDomain).New("hindsight client is nil")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(req.BaseURL), "/")
	if baseURL == "" {
		baseURL = c.baseURL
	}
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
	case resp.StatusCode == http.StatusTooManyRequests:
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
