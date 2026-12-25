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
	maxHindsightResponseBodyBytes       = 4 << 20
	hindsightTypeObservation            = "observation"
	defaultHindsightRecallMaxTokens     = 512
)

// HindsightEntityInput represents an entity hint passed to Hindsight retain.
type HindsightEntityInput struct {
	Text string `json:"text"`
	Type string `json:"type,omitempty"`
}

// HindsightRetainItem is one item sent to POST /v1/default/banks/{bank_id}/memories.
type HindsightRetainItem struct {
	Content    string                 `json:"content"`
	Context    string                 `json:"context,omitempty"`
	Timestamp  string                 `json:"timestamp,omitempty"`
	DocumentID string                 `json:"document_id"`
	Tags       []string               `json:"tags,omitempty"`
	Entities   []HindsightEntityInput `json:"entities,omitempty"`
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

// HindsightRecallRequest is the payload for POST /v1/default/banks/{bank_id}/memories/recall.
type HindsightRecallRequest struct {
	Query     string   `json:"query"`
	Types     []string `json:"types,omitempty"`
	MaxTokens int      `json:"max_tokens,omitempty"`
	Budget    string   `json:"budget,omitempty"`
}

// HindsightRecallScores carries Hindsight's fusion and reranker scores for one recalled item.
type HindsightRecallScores struct {
	Final    float64  `json:"final"`
	Reranker float64  `json:"reranker"`
	Semantic *float64 `json:"semantic,omitempty"`
	Keyword  *float64 `json:"keyword,omitempty"`
}

// HindsightRecallItem represents one memory unit returned by Hindsight recall.
type HindsightRecallItem struct {
	ID          string                 `json:"id"`
	Text        string                 `json:"text"`
	Type        string                 `json:"type"`
	Context     string                 `json:"context,omitempty"`
	DocumentID  string                 `json:"document_id,omitempty"`
	OccurredAt  string                 `json:"occurred_start,omitempty"`
	MentionedAt string                 `json:"mentioned_at,omitempty"`
	Tags        []string               `json:"tags,omitempty"`
	Entities    []string               `json:"entities,omitempty"`
	Scores      *HindsightRecallScores `json:"scores,omitempty"`
}

// HindsightRecallResponse wraps the results array returned by Hindsight recall.
type HindsightRecallResponse struct {
	Results []HindsightRecallItem `json:"results"`
}

// HindsightListMemoriesRequest defines query parameters for GET /v1/default/banks/{bank_id}/memories/list.
type HindsightListMemoriesRequest struct {
	Type   string
	Query  string
	Limit  int
	Offset int
}

// HindsightMemoryItem represents one memory unit returned by Hindsight memories/list.
type HindsightMemoryItem struct {
	ID          string   `json:"id"`
	Text        string   `json:"text"`
	Type        string   `json:"type"`
	State       string   `json:"state,omitempty"`
	Context     string   `json:"context,omitempty"`
	DocumentID  string   `json:"document_id,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	CreatedAt   string   `json:"created_at,omitempty"`
	MentionedAt string   `json:"mentioned_at,omitempty"`
}

// HindsightListMemoriesResponse wraps paginated items returned by Hindsight memories/list.
type HindsightListMemoriesResponse struct {
	Items []HindsightMemoryItem `json:"items"`
	Total int                   `json:"total"`
}

// HindsightBankStats summarizes aggregate counters returned by GET /v1/default/banks/{bank_id}/stats.
type HindsightBankStats struct {
	BankID               string         `json:"bank_id"`
	TotalNodes           int            `json:"total_nodes"`
	TotalDocuments       int            `json:"total_documents"`
	TotalLinks           int            `json:"total_links"`
	NodesByFactType      map[string]int `json:"nodes_by_fact_type,omitempty"`
	PendingOperations    int            `json:"pending_operations,omitempty"`
	PendingConsolidation int            `json:"pending_consolidation,omitempty"`
	FailedOperations     int            `json:"failed_operations,omitempty"`
	FailedConsolidation  int            `json:"failed_consolidation,omitempty"`
	LastConsolidatedAt   string         `json:"last_consolidated_at,omitempty"`
	LastMemoryWriteAt    string         `json:"last_memory_write_at,omitempty"`
}

// HindsightClient executes synchronous retain, recall, list, and stats calls against Hindsight.
type HindsightClient interface {
	Retain(ctx context.Context, bankID string, req HindsightRetainRequest) (HindsightRetainResult, error)
	Recall(ctx context.Context, bankID string, req HindsightRecallRequest) (HindsightRecallResponse, error)
	ListMemories(ctx context.Context, bankID string, req HindsightListMemoriesRequest) (HindsightListMemoriesResponse, error)
	Stats(ctx context.Context, bankID string) (HindsightBankStats, error)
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

func (c *HTTPHindsightClient) validateReadTarget(bankID string) (string, string, error) {
	baseURL := c.effectiveBaseURL("")
	trimmedBank := strings.TrimSpace(bankID)
	if baseURL == "" {
		return "", "", oops.In(errDomain).New("hindsight base url is empty")
	}
	if trimmedBank == "" {
		return "", "", oops.In(errDomain).New("hindsight bank_id is empty")
	}
	return baseURL, trimmedBank, nil
}

func (c *HTTPHindsightClient) doJSON(ctx context.Context, method, endpoint, bankID, op string, body []byte, out any) error {
	var bodyReader io.Reader = http.NoBody
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, endpoint, bodyReader)
	if err != nil {
		return oops.In(errDomain).With("bank_id", bankID, "op", op).Wrapf(err, "build hindsight %s request", op)
	}
	httpReq.Header.Set("Accept", "application/json")
	if body != nil {
		httpReq.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return oops.In(errDomain).With("bank_id", bankID, "op", op).Wrapf(err, "hindsight %s request failed", op)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxHindsightResponseBodyBytes))
	if err != nil {
		return oops.In(errDomain).With("bank_id", bankID, "op", op).Wrapf(err, "read hindsight %s response", op)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		msg := strings.TrimSpace(string(respBody))
		if len(msg) > maxHindsightErrorBodyBytes {
			msg = msg[:maxHindsightErrorBodyBytes]
		}
		return oops.In(errDomain).With("bank_id", bankID, "op", op, "status_code", resp.StatusCode).Errorf("hindsight %s returned HTTP %d: %s", op, resp.StatusCode, msg)
	}
	if err := json.Unmarshal(respBody, out); err != nil {
		return oops.In(errDomain).With("bank_id", bankID, "op", op).Wrapf(err, "decode hindsight %s response", op)
	}
	return nil
}

// Recall executes POST /v1/default/banks/{bank_id}/memories/recall.
// Empty Types defaults to ["observation"] so callers recall synthesized observations by default.
func (c *HTTPHindsightClient) Recall(ctx context.Context, bankID string, req HindsightRecallRequest) (HindsightRecallResponse, error) {
	baseURL, trimmedBank, err := c.validateReadTarget(bankID)
	if err != nil {
		return HindsightRecallResponse{}, err
	}
	query := strings.TrimSpace(req.Query)
	if query == "" {
		return HindsightRecallResponse{}, oops.In(errDomain).New("hindsight recall query is empty")
	}
	payload := req
	payload.Query = query
	if len(payload.Types) == 0 {
		payload.Types = []string{hindsightTypeObservation}
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return HindsightRecallResponse{}, oops.In(errDomain).With("bank_id", trimmedBank).Wrapf(err, "marshal hindsight recall payload")
	}
	endpoint := baseURL + "/v1/default/banks/" + url.PathEscape(trimmedBank) + "/memories/recall"
	var out HindsightRecallResponse
	if err := c.doJSON(ctx, http.MethodPost, endpoint, trimmedBank, "recall", bodyBytes, &out); err != nil {
		return HindsightRecallResponse{}, err
	}
	return out, nil
}

// ListMemories executes GET /v1/default/banks/{bank_id}/memories/list.
func (c *HTTPHindsightClient) ListMemories(ctx context.Context, bankID string, req HindsightListMemoriesRequest) (HindsightListMemoriesResponse, error) {
	baseURL, trimmedBank, err := c.validateReadTarget(bankID)
	if err != nil {
		return HindsightListMemoriesResponse{}, err
	}
	q := url.Values{}
	if t := strings.TrimSpace(req.Type); t != "" {
		q.Set("type", t)
	}
	if search := strings.TrimSpace(req.Query); search != "" {
		q.Set("q", search)
	}
	if req.Limit > 0 {
		q.Set("limit", strconv.Itoa(req.Limit))
	}
	if req.Offset > 0 {
		q.Set("offset", strconv.Itoa(req.Offset))
	}
	endpoint := baseURL + "/v1/default/banks/" + url.PathEscape(trimmedBank) + "/memories/list"
	if encoded := q.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}
	var out HindsightListMemoriesResponse
	if err := c.doJSON(ctx, http.MethodGet, endpoint, trimmedBank, "list_memories", nil, &out); err != nil {
		return HindsightListMemoriesResponse{}, err
	}
	return out, nil
}

// Stats executes GET /v1/default/banks/{bank_id}/stats.
func (c *HTTPHindsightClient) Stats(ctx context.Context, bankID string) (HindsightBankStats, error) {
	baseURL, trimmedBank, err := c.validateReadTarget(bankID)
	if err != nil {
		return HindsightBankStats{}, err
	}
	endpoint := baseURL + "/v1/default/banks/" + url.PathEscape(trimmedBank) + "/stats"
	var out HindsightBankStats
	if err := c.doJSON(ctx, http.MethodGet, endpoint, trimmedBank, "stats", nil, &out); err != nil {
		return HindsightBankStats{}, err
	}
	return out, nil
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
