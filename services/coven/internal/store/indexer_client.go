package store

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/k8sauth"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/coven/internal/config"
)

// TrajectoryContext carries the retrieved-memory facts and tool calls for one thread.
type TrajectoryContext struct {
	RetrievedFacts []string `json:"retrieved_facts"`
	ToolCalls      []string `json:"tool_calls"`
}

// IndexerClient reads per-thread trajectory context from the transcripts
// indexer service. It is dark: no live caller uses it until the indexed-event
// cutover chunk wires it in. Reads are stack-filtered per Roles N5.
type IndexerClient struct {
	baseURL    string
	stack      string
	maxSteps   int
	httpClient *http.Client
}

// NewIndexerClient builds an IndexerClient for stack against baseURL. A nil httpClient sends the
// ServiceAccount token read from tokenPath (empty means k8sauth.DefaultTokenPath).
func NewIndexerClient(baseURL, stack, tokenPath string, httpClient *http.Client) *IndexerClient {
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout:   15 * time.Second,
			Transport: k8sauth.NewServiceAccountTransport(http.DefaultTransport, tokenPath),
		}
	}
	return &IndexerClient{
		baseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		stack:      config.NormalizeStack(stack),
		maxSteps:   config.DefaultExtractMaxSteps,
		httpClient: tracing.Client(httpClient),
	}
}

// SetMaxSteps overrides how many trajectory steps one read requests.
func (c *IndexerClient) SetMaxSteps(n int) {
	if c == nil || n <= 0 {
		return
	}
	c.maxSteps = n
}

// GetTrajectoryContext fetches retrieved facts and tool calls for threadID,
// filtered to the target agent (or client's default stack). Empty thread IDs return zero without a request.
func (c *IndexerClient) GetTrajectoryContext(ctx context.Context, agent, threadID string) (TrajectoryContext, error) {
	var zero TrajectoryContext
	if c == nil || strings.TrimSpace(c.baseURL) == "" {
		return zero, oops.In(errDomain).Errorf("indexer client: transcripts URL is not configured")
	}
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return zero, nil
	}
	targetAgent := c.stack
	if a := strings.TrimSpace(agent); a != "" {
		targetAgent = config.NormalizeStack(a)
	}
	endpoint := fmt.Sprintf("%s/transcripts/threads/%s/trajectory?%s",
		c.baseURL, url.PathEscape(threadID), c.query(targetAgent).Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, http.NoBody)
	if err != nil {
		return zero, oops.In(errDomain).Wrapf(err, "indexer client: failed to build trajectory request")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return zero, oops.In(errDomain).Wrapf(err, "indexer client: trajectory request failed")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return zero, oops.In(errDomain).Wrapf(err, "indexer client: failed to read trajectory response")
	}
	if resp.StatusCode != http.StatusOK {
		return zero, oops.In(errDomain).Errorf("indexer client: trajectory request returned status %d", resp.StatusCode)
	}
	var got TrajectoryContext
	if err := json.Unmarshal(body, &got); err != nil {
		return zero, oops.In(errDomain).Wrapf(err, "indexer client: failed to decode trajectory response")
	}
	return got, nil
}

func (c *IndexerClient) query(agent string) url.Values {
	q := url.Values{}
	q.Set("agent", agent)
	q.Set("stack", agent)
	if c.maxSteps > 0 {
		q.Set("limit", strconv.Itoa(c.maxSteps))
	}
	return q
}
