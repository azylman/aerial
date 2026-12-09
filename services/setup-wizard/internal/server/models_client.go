package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/setup-wizard/internal/harness"
)

const modelDiscoveryTimeout = 2 * time.Second

// ModelDiscoveryClient fetches live CLI model options from eri-restate.
type ModelDiscoveryClient interface {
	DiscoverModels(ctx context.Context) (string, []harness.ModelOption, error)
}

type httpModelDiscoveryClient struct {
	baseURL    string
	httpClient *http.Client
}

// NewModelDiscoveryClient constructs a best-effort HTTP client targeting
// eri-restate's GET /internal/models endpoint with a 2-second default timeout.
func NewModelDiscoveryClient(baseURL string, hc *http.Client) ModelDiscoveryClient {
	if hc == nil {
		hc = &http.Client{
			Transport: &http.Transport{},
			Timeout:   modelDiscoveryTimeout,
		}
	}
	return &httpModelDiscoveryClient{
		baseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		httpClient: hc,
	}
}

func (c *httpModelDiscoveryClient) DiscoverModels(ctx context.Context) (string, []harness.ModelOption, error) {
	if c.baseURL == "" {
		return "", nil, oops.In(errDomain).New("model discovery base URL is empty")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/internal/models", http.NoBody)
	if err != nil {
		return "", nil, oops.In(errDomain).Wrapf(err, "build model discovery request")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", nil, oops.In(errDomain).Wrapf(err, "fetch models from eri-restate")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", nil, oops.In(errDomain).With("status_code", resp.StatusCode).Errorf("model discovery failed with status %d", resp.StatusCode)
	}
	var snap struct {
		Engine string                `json:"engine"`
		Models []harness.ModelOption `json:"models"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONBodyBytes)).Decode(&snap); err != nil {
		return "", nil, oops.In(errDomain).Wrapf(err, "decode model discovery response")
	}
	return snap.Engine, snap.Models, nil
}
