package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	mcpclient "github.com/azylman/aerial/pkg/mcpkit/client"
	"github.com/azylman/aerial/pkg/tracing"
)

// ContextConsultClient queries external context (calendar, memory) mid-call.
type ContextConsultClient interface {
	ConsultCalendar(ctx context.Context, query, startISO, endISO string) (string, error)
	ConsultMemory(ctx context.Context, query string) (string, error)
}

// ConsultOption configures HTTPContextConsultClient.
type ConsultOption func(*HTTPContextConsultClient)

// WithCovenHTTPClient configures a custom HTTP client for Coven MCP requests.
func WithCovenHTTPClient(hc *http.Client) ConsultOption {
	return func(c *HTTPContextConsultClient) {
		if hc != nil {
			c.covenHTTPClient = hc
		}
	}
}

// HTTPContextConsultClient implements ContextConsultClient over HTTP.
type HTTPContextConsultClient struct {
	googleMCPURL    string
	covenURL        string
	httpClient      *http.Client
	covenHTTPClient *http.Client
	mcp             *mcpclient.Client
	covenMCP        *mcpclient.Client
}

// NewHTTPContextConsultClient initializes an HTTPContextConsultClient.
func NewHTTPContextConsultClient(googleMCPURL, covenURL string, opts ...ConsultOption) *HTTPContextConsultClient {
	c := &HTTPContextConsultClient{
		googleMCPURL: strings.TrimRight(googleMCPURL, "/"),
		covenURL:     strings.TrimRight(covenURL, "/"),
		httpClient:   tracing.Client(&http.Client{Timeout: 10 * time.Second}),
	}
	for _, opt := range opts {
		opt(c)
	}
	c.mcp = mcpclient.NewClient(c.googleMCPURL, "prospera", c.httpClient)
	if c.covenURL != "" {
		covenMCPURL := c.covenURL
		if !strings.HasSuffix(covenMCPURL, "/mcp") {
			covenMCPURL += "/mcp"
		}
		covenClient := c.covenHTTPClient
		if covenClient == nil {
			covenClient = c.httpClient
		}
		c.covenMCP = mcpclient.NewClient(covenMCPURL, "prospera", covenClient)
	}
	return c
}

// ConsultCalendar calls google-mcp over Streamable HTTP MCP to query calendar events or availability.
func (c *HTTPContextConsultClient) ConsultCalendar(ctx context.Context, _ string, startISO, endISO string) (string, error) {
	if c.googleMCPURL == "" {
		return "Calendar consultation unavailable (no Google MCP configured)", nil
	}

	now := time.Now().UTC()
	tMin := strings.TrimSpace(startISO)
	if tMin == "" {
		tMin = now.Format(time.RFC3339)
	}
	tMax := strings.TrimSpace(endISO)
	if tMax == "" {
		tMax = now.AddDate(0, 0, 30).Format(time.RFC3339)
	}
	text, err := c.mcp.CallTool(ctx, "get_events", map[string]any{"time_min": tMin, "time_max": tMax, "max_results": 25})
	if err != nil {
		return "", err
	}
	if text == "" {
		return "No matching calendar events found.", nil
	}
	return text, nil
}

// Close ends the cached MCP sessions, if any.
func (c *HTTPContextConsultClient) Close() error {
	if c == nil {
		return nil
	}
	var errs []error
	if c.mcp != nil {
		errs = append(errs, c.mcp.Close())
	}
	if c.covenMCP != nil {
		errs = append(errs, c.covenMCP.Close())
	}
	return errors.Join(errs...)
}

const noMemoryContextMsg = "No relevant memory context found."

// ConsultMemory queries Coven over Streamable HTTP MCP for background facts.
func (c *HTTPContextConsultClient) ConsultMemory(ctx context.Context, query string) (string, error) {
	if c.covenURL == "" || c.covenMCP == nil {
		return "Memory consultation unavailable (no Coven configured)", nil
	}

	q := strings.TrimSpace(query)
	if q == "" {
		return noMemoryContextMsg, nil
	}

	text, err := c.covenMCP.CallTool(ctx, "memory_search", map[string]any{
		"query": q,
		"limit": 10,
	})
	if err != nil {
		return "", err
	}

	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return noMemoryContextMsg, nil
	}

	var payload struct {
		Facts []struct {
			FactText string `json:"fact_text"`
		} `json:"facts"`
	}
	if err := json.Unmarshal([]byte(trimmed), &payload); err == nil {
		lines := make([]string, 0, len(payload.Facts))
		for _, f := range payload.Facts {
			if ft := strings.TrimSpace(f.FactText); ft != "" {
				lines = append(lines, ft)
			}
		}
		if len(lines) == 0 {
			return noMemoryContextMsg, nil
		}
		return strings.Join(lines, "\n"), nil
	}

	return trimmed, nil
}
