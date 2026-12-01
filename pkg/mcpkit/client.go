package mcpkit

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ClientOption configures a Client constructed by NewClient.
type ClientOption func(*Client)

// WithHeaders configures static HTTP headers sent on every outbound MCP request
// to the configured endpoint origin without overwriting per-request headers or
// mutating the caller's *http.Client.
func WithHeaders(headers map[string]string) ClientOption {
	return func(c *Client) {
		if c.headers == nil {
			c.headers = make(map[string]string, len(headers))
		}
		maps.Copy(c.headers, headers)
	}
}

type headerRoundTripper struct {
	base         http.RoundTripper
	headers      map[string]string
	originScheme string
	originHost   string
}

func (h *headerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL == nil || !strings.EqualFold(req.URL.Scheme, h.originScheme) || !strings.EqualFold(req.URL.Host, h.originHost) {
		return h.base.RoundTrip(req)
	}
	clone := req.Clone(req.Context())
	for k, v := range h.headers {
		if clone.Header.Get(k) == "" {
			clone.Header.Set(k, v)
		}
	}
	return h.base.RoundTrip(clone)
}

// Client calls tools on a Streamable-HTTP MCP server through one go-sdk
// client session, created lazily and reused across calls.
type Client struct {
	endpoint   string
	name       string
	httpClient *http.Client
	headers    map[string]string
	mu         sync.Mutex
	cached     *mcp.ClientSession
}

// NewClient returns a Client for endpoint that identifies itself as clientName.
// A nil httpClient means a client with a 90s timeout.
func NewClient(endpoint, clientName string, httpClient *http.Client, opts ...ClientOption) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 90 * time.Second}
	}
	c := &Client{endpoint: endpoint, name: clientName, httpClient: httpClient}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	if len(c.headers) > 0 {
		cloned := *c.httpClient
		base := cloned.Transport
		if base == nil {
			base = http.DefaultTransport
		}
		var originScheme, originHost string
		if u, err := url.Parse(endpoint); err == nil {
			originScheme = u.Scheme
			originHost = u.Host
		}
		cloned.Transport = &headerRoundTripper{
			base:         base,
			headers:      c.headers,
			originScheme: originScheme,
			originHost:   originHost,
		}
		c.httpClient = &cloned
	}
	return c
}

func (c *Client) session(ctx context.Context) (*mcp.ClientSession, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cached != nil {
		return c.cached, nil
	}
	client := mcp.NewClient(&mcp.Implementation{Name: c.name, Version: "1.0"}, nil)
	transport := &mcp.StreamableClientTransport{Endpoint: c.endpoint, HTTPClient: c.httpClient, MaxRetries: -1, DisableStandaloneSSE: true}
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return nil, fmt.Errorf("session init failed: %w", err)
	}
	c.cached = session
	return session, nil
}

// dropSession forgets a session whose connection broke so the next call
// reconnects, and returns the session's close error.
func (c *Client) dropSession(session *mcp.ClientSession) error {
	c.mu.Lock()
	if c.cached == session {
		c.cached = nil
	}
	c.mu.Unlock()
	return session.Close()
}

// Close ends the cached session, if any.
func (c *Client) Close() error {
	c.mu.Lock()
	session := c.cached
	c.cached = nil
	c.mu.Unlock()
	if session == nil {
		return nil
	}
	return session.Close()
}

// ListTools returns all tools advertised by the MCP server, iterating across
// all pages. A session the server no longer knows is recreated once.
func (c *Client) ListTools(ctx context.Context) ([]*mcp.Tool, error) {
	tools, err := c.listTools(ctx)
	if errors.Is(err, mcp.ErrSessionMissing) {
		tools, err = c.listTools(ctx)
	}
	return tools, err
}

func (c *Client) listTools(ctx context.Context) ([]*mcp.Tool, error) {
	session, err := c.session(ctx)
	if err != nil {
		return nil, err
	}
	var tools []*mcp.Tool
	for tool, iterErr := range session.Tools(ctx, nil) {
		if iterErr != nil {
			listErr := fmt.Errorf("failed to list tools: %w", iterErr)
			if isCallerCancel(ctx, iterErr) {
				return nil, listErr
			}
			if _, isWire := errors.AsType[*jsonrpc.Error](iterErr); isWire {
				return nil, listErr
			}
			return nil, errors.Join(listErr, c.dropSession(session))
		}
		tools = append(tools, tool)
	}
	return tools, nil
}

func isCallerCancel(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// CallTool runs a tool and returns its newline-joined text content. A session
// the server no longer knows is recreated once; an isError result is an error
// carrying the tool's text.
func (c *Client) CallTool(ctx context.Context, tool string, args map[string]any) (string, error) {
	text, err := c.callTool(ctx, tool, args)
	if errors.Is(err, mcp.ErrSessionMissing) {
		text, err = c.callTool(ctx, tool, args)
	}
	return text, err
}

func (c *Client) callTool(ctx context.Context, tool string, args map[string]any) (string, error) {
	session, err := c.session(ctx)
	if err != nil {
		return "", err
	}
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		callErr := fmt.Errorf("failed to call tool %s: %w", tool, err)
		if isCallerCancel(ctx, err) {
			return "", callErr
		}
		if _, isWire := errors.AsType[*jsonrpc.Error](err); isWire {
			return "", callErr
		}
		return "", errors.Join(callErr, c.dropSession(session))
	}
	var parts []string
	for _, content := range res.Content {
		if tc, ok := content.(*mcp.TextContent); ok && tc.Text != "" {
			parts = append(parts, tc.Text)
		}
	}
	text := strings.Join(parts, "\n")
	if res.IsError {
		return "", fmt.Errorf("tool returned error: %s", text)
	}
	return text, nil
}
