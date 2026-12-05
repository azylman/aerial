package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/k8sauth"
)

// CardAPIResponse decodes the response body returned by eri's internal card endpoints.
type CardAPIResponse struct {
	Status           string `json:"status"`
	CardKey          string `json:"card_key"`
	MessageID        string `json:"message_id,omitempty"`
	SinkRequestedSeq int64  `json:"sink_requested_seq"`
	SinkAppliedSeq   int64  `json:"sink_applied_seq"`
}

// CardClient talks to eri's normalized card HTTP API.
type CardClient interface {
	UpsertCard(ctx context.Context, cardKey string, req cardwire.UpsertCardRequest) (CardAPIResponse, error)
	PatchCardStep(ctx context.Context, cardKey, stepKey string, req cardwire.PatchCardStepRequest) (CardAPIResponse, error)
}

// HTTPCardClient calls eri's /internal/cards endpoints over HTTP.
type HTTPCardClient struct {
	baseURL string
	client  *http.Client
}

// NewHTTPCardClient constructs a CardClient targeting baseURL.
func NewHTTPCardClient(baseURL string, client *http.Client) *HTTPCardClient {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	return &HTTPCardClient{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		client:  client,
	}
}

func (c *HTTPCardClient) doJSON(ctx context.Context, method, targetURL string, payload any) (CardAPIResponse, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return CardAPIResponse{}, oops.In(errDomain).Wrapf(err, "cards client: marshal request")
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bytes.NewReader(body))
	if err != nil {
		return CardAPIResponse{}, oops.In(errDomain).Wrapf(err, "cards client: build request")
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return CardAPIResponse{}, oops.In(errDomain).Wrapf(err, "cards client: %s %s", method, targetURL)
	}
	defer resp.Body.Close()

	respBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if readErr != nil {
		return CardAPIResponse{}, oops.In(errDomain).Wrapf(readErr, "cards client: read response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return CardAPIResponse{}, oops.In(errDomain).Errorf("cards client: %s %s returned status %d: %s", method, targetURL, resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}
	var out CardAPIResponse
	if len(respBytes) > 0 {
		if err := json.Unmarshal(respBytes, &out); err != nil {
			return CardAPIResponse{}, oops.In(errDomain).Wrapf(err, "cards client: decode response")
		}
	}
	return out, nil
}

// UpsertCard calls PUT /internal/cards/{card_key}.
func (c *HTTPCardClient) UpsertCard(ctx context.Context, cardKey string, req cardwire.UpsertCardRequest) (CardAPIResponse, error) {
	targetURL := fmt.Sprintf("%s/internal/cards/%s", c.baseURL, url.PathEscape(strings.TrimSpace(cardKey)))
	return c.doJSON(ctx, http.MethodPut, targetURL, req)
}

// PatchCardStep calls PATCH /internal/cards/{card_key}/steps/{step_key}.
func (c *HTTPCardClient) PatchCardStep(ctx context.Context, cardKey, stepKey string, req cardwire.PatchCardStepRequest) (CardAPIResponse, error) {
	targetURL := fmt.Sprintf("%s/internal/cards/%s/steps/%s", c.baseURL, url.PathEscape(strings.TrimSpace(cardKey)), url.PathEscape(strings.TrimSpace(stepKey)))
	return c.doJSON(ctx, http.MethodPatch, targetURL, req)
}

// SATokenPath returns the ServiceAccount token file the pool's outbound clients send; empty
// (including on a nil pool) means k8sauth.DefaultTokenPath.
func (p *WorkerPool) SATokenPath() string {
	if p == nil {
		return ""
	}
	return p.cfg.SATokenPath
}

func (p *WorkerPool) eriHTTPClient() *http.Client {
	if p != nil && p.cfg.EriHTTPClient != nil {
		return p.cfg.EriHTTPClient
	}
	return &http.Client{
		Timeout:   10 * time.Second,
		Transport: k8sauth.NewServiceAccountTransport(nil, p.SATokenPath()),
	}
}

func (p *WorkerPool) resolveEriAPIURL() string {
	if p == nil {
		return ""
	}
	return strings.TrimRight(strings.TrimSpace(p.cfg.EriURL), "/")
}

func (p *WorkerPool) cardClient() CardClient {
	if p == nil {
		return nil
	}
	if p.cfg.CardClient != nil {
		return p.cfg.CardClient
	}
	eriURL := p.resolveEriAPIURL()
	if eriURL == "" {
		return nil
	}
	return NewHTTPCardClient(eriURL, p.eriHTTPClient())
}

// PatchCardStepLines PATCHes prose_line and tool_line on a single normalized card step directly on eri.
func (p *WorkerPool) PatchCardStepLines(ctx context.Context, cardKey, stepKey, proseLine, toolLine string) error {
	cardKey = strings.TrimSpace(cardKey)
	stepKey = strings.TrimSpace(stepKey)
	if cardKey == "" || stepKey == "" {
		return nil
	}
	client := p.cardClient()
	if client == nil {
		return nil
	}
	prose := strings.TrimSpace(proseLine)
	tool := strings.TrimSpace(toolLine)
	_, err := client.PatchCardStep(ctx, cardKey, stepKey, cardwire.PatchCardStepRequest{
		ProseLine: &prose,
		ToolLine:  &tool,
		Source:    "eri-restate",
	})
	return err
}
