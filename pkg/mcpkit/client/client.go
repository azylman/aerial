package client

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/oops"
)

const (
	errDomain                 = "pkg.client"
	mcpParamHeaderPrefx       = "Mcp-Param-"
	base64HeaderPrefix        = "=?base64?"
	base64HeaderSuffix        = "?="
	jsonrpcCodeHeaderMismatch = -32020
)

type paramHeaderBinding struct {
	path   []string
	header string
}

type callHeadersContextKey struct{}

func withCallHeaders(ctx context.Context, headers map[string]string) context.Context {
	if len(headers) == 0 {
		return ctx
	}
	return context.WithValue(ctx, callHeadersContextKey{}, headers)
}

func callHeadersFromContext(ctx context.Context) map[string]string {
	if ctx == nil {
		return nil
	}
	if headers, ok := ctx.Value(callHeadersContextKey{}).(map[string]string); ok {
		return headers
	}
	return nil
}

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

type clientRoundTripper struct {
	base         http.RoundTripper
	headers      map[string]string
	originScheme string
	originHost   string
}

func (h *clientRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	outReq := req
	callHeaders := callHeadersFromContext(req.Context())
	if (len(h.headers) > 0 || len(callHeaders) > 0) && req.URL != nil && strings.EqualFold(req.URL.Scheme, h.originScheme) && strings.EqualFold(req.URL.Host, h.originHost) {
		clone := req.Clone(req.Context())
		for k, v := range h.headers {
			if clone.Header.Get(k) == "" {
				clone.Header.Set(k, v)
			}
		}
		for k, v := range callHeaders {
			if clone.Header.Get(k) == "" {
				clone.Header.Set(k, v)
			}
		}
		outReq = clone
	}
	resp, err := h.base.RoundTrip(outReq)
	if err == nil && resp != nil && resp.StatusCode == http.StatusNotFound && outReq.Header.Get("Mcp-Session-Id") != "" {
		// go-sdk decodes a JSON-RPC error body from non-2xx responses before
		// checking for 404, which would hide ErrSessionMissing behind a wire
		// *jsonrpc.Error. Clearing the body on a 404 session response lets
		// go-sdk surface ErrSessionMissing directly.
		_ = resp.Body.Close()
		resp.Body = http.NoBody
		resp.ContentLength = 0
	}
	return resp, err
}

// Client calls tools on a Streamable-HTTP MCP server through one go-sdk
// client session, created lazily and reused across calls.
type Client struct {
	endpoint          string
	name              string
	httpClient        *http.Client
	headers           map[string]string
	mu                sync.Mutex
	cached            *mcp.ClientSession
	toolParamHeaders  map[string][]paramHeaderBinding
	toolHeadersLoaded bool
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
	cloned.Transport = &clientRoundTripper{
		base:         base,
		headers:      c.headers,
		originScheme: originScheme,
		originHost:   originHost,
	}
	c.httpClient = &cloned
	return c
}

func (c *Client) session(ctx context.Context) (*mcp.ClientSession, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cached != nil {
		return c.cached, nil
	}
	client := mcp.NewClient(&mcp.Implementation{Name: c.name, Version: "1.0"}, &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) {
			c.mu.Lock()
			c.toolParamHeaders = nil
			c.toolHeadersLoaded = false
			c.mu.Unlock()
		},
	})
	transport := &mcp.StreamableClientTransport{Endpoint: c.endpoint, HTTPClient: c.httpClient, MaxRetries: -1, DisableStandaloneSSE: true}
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "session init failed")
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
		c.toolParamHeaders = nil
		c.toolHeadersLoaded = false
	}
	c.mu.Unlock()
	return session.Close()
}

// Close ends the cached session, if any.
func (c *Client) Close() error {
	c.mu.Lock()
	session := c.cached
	c.cached = nil
	c.toolParamHeaders = nil
	c.toolHeadersLoaded = false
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
	if isSessionMissing(err) {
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
			listErr := oops.In(errDomain).Wrapf(iterErr, "failed to list tools")
			if isCallerCancel(ctx, iterErr) {
				return nil, listErr
			}
			if isSessionMissing(iterErr) {
				return nil, errors.Join(listErr, c.dropSession(session))
			}
			if _, isWire := errors.AsType[*jsonrpc.Error](iterErr); isWire {
				return nil, listErr
			}
			return nil, errors.Join(listErr, c.dropSession(session))
		}
		tools = append(tools, tool)
	}
	paramHeaders := extractToolParamHeaders(tools)
	c.mu.Lock()
	if c.cached == session {
		c.toolParamHeaders = paramHeaders
		c.toolHeadersLoaded = true
	}
	c.mu.Unlock()
	return tools, nil
}

func isCallerCancel(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func isSessionMissing(err error) bool {
	if errors.Is(err, mcp.ErrSessionMissing) {
		return true
	}
	if rpcErr, ok := errors.AsType[*jsonrpc.Error](err); ok {
		return rpcErr.Code == jsonrpc.CodeInvalidRequest &&
			strings.Contains(strings.ToLower(rpcErr.Message), "session")
	}
	return false
}

func isHeaderMismatch(err error) bool {
	rpcErr, ok := errors.AsType[*jsonrpc.Error](err)
	return ok && rpcErr.Code == jsonrpcCodeHeaderMismatch
}

// CallTool runs a tool and returns its newline-joined text content. A session
// the server no longer knows is recreated once, and a SEP-2243 header-mismatch
// (-32020) refreshes the cached tool schemas and retries once; an isError
// result is an error carrying the tool's text.
func (c *Client) CallTool(ctx context.Context, tool string, args map[string]any) (string, error) {
	text, err := c.callTool(ctx, tool, args)
	if isSessionMissing(err) || isHeaderMismatch(err) {
		text, err = c.callTool(ctx, tool, args)
	}
	return text, err
}

func (c *Client) callTool(ctx context.Context, tool string, args map[string]any) (string, error) {
	c.mu.Lock()
	loaded := c.toolHeadersLoaded
	c.mu.Unlock()
	if !loaded {
		if _, err := c.listTools(ctx); err != nil {
			if isCallerCancel(ctx, err) || isSessionMissing(err) {
				return "", err
			}
		}
	}
	session, err := c.session(ctx)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	paramMap := c.toolParamHeaders[tool]
	c.mu.Unlock()
	callCtx := withCallHeaders(ctx, buildParamHeaders(paramMap, args))
	res, err := session.CallTool(callCtx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		callErr := oops.In(errDomain).With("tool", tool).Wrapf(err, "failed to call tool %s", tool)
		if isCallerCancel(ctx, err) {
			return "", callErr
		}
		if isSessionMissing(err) {
			return "", errors.Join(callErr, c.dropSession(session))
		}
		if isHeaderMismatch(err) {
			c.clearToolParamHeaders(session)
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
		return "", oops.In(errDomain).Errorf("tool returned error: %s", text)
	}
	return text, nil
}

func (c *Client) clearToolParamHeaders(session *mcp.ClientSession) {
	c.mu.Lock()
	if c.cached == session {
		c.toolParamHeaders = nil
		c.toolHeadersLoaded = false
	}
	c.mu.Unlock()
}

func extractToolParamHeaders(tools []*mcp.Tool) map[string][]paramHeaderBinding {
	var result map[string][]paramHeaderBinding
	for _, tool := range tools {
		if tool.Name == "" {
			continue
		}
		schema, ok := tool.InputSchema.(map[string]any)
		if !ok || len(schema) == 0 {
			continue
		}
		props, ok := schema["properties"].(map[string]any)
		if !ok || len(props) == 0 {
			continue
		}
		bindings := collectToolParamHeaders(props, nil, nil)
		if len(bindings) == 0 {
			continue
		}
		if result == nil {
			result = make(map[string][]paramHeaderBinding)
		}
		result[tool.Name] = bindings
	}
	return result
}

func collectToolParamHeaders(props map[string]any, prefix []string, out []paramHeaderBinding) []paramHeaderBinding {
	for paramName, rawProp := range props {
		propMap, ok := rawProp.(map[string]any)
		if !ok {
			continue
		}
		path := make([]string, len(prefix)+1)
		copy(path, prefix)
		path[len(prefix)] = paramName

		if suffix, ok := propMap["x-mcp-header"].(string); ok && isValidHeaderSuffix(suffix) {
			out = append(out, paramHeaderBinding{path: path, header: suffix})
		}
		if nested, ok := propMap["properties"].(map[string]any); ok && len(nested) > 0 {
			out = collectToolParamHeaders(nested, path, out)
		}
	}
	return out
}

func isValidHeaderSuffix(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if !isHTTPTokenChar(c) {
			return false
		}
	}
	return true
}

func isHTTPTokenChar(c rune) bool {
	if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
		return true
	}
	switch c {
	case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
		return true
	}
	return false
}

func lookupParamArg(args map[string]any, path []string) (any, bool) {
	var cur any = args
	for _, part := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = m[part]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

func buildParamHeaders(bindings []paramHeaderBinding, args map[string]any) map[string]string {
	if len(bindings) == 0 || len(args) == 0 {
		return nil
	}
	var headers map[string]string
	for _, b := range bindings {
		val, ok := lookupParamArg(args, b.path)
		if !ok {
			continue
		}
		formatted, ok := formatParamHeaderValue(val)
		if !ok {
			continue
		}
		if headers == nil {
			headers = make(map[string]string, len(bindings))
		}
		headers[mcpParamHeaderPrefx+b.header] = formatted
	}
	return headers
}

func encodeParamHeaderValue(s string) string {
	if requiresBase64Encoding(s) {
		return base64HeaderPrefix + base64.StdEncoding.EncodeToString([]byte(s)) + base64HeaderSuffix
	}
	return s
}

func requiresBase64Encoding(s string) bool {
	if s == "" {
		return false
	}
	if s[0] == ' ' || s[0] == '\t' || s[len(s)-1] == ' ' || s[len(s)-1] == '\t' {
		return true
	}
	for _, c := range s {
		if c < 0x20 || c > 0x7E {
			return true
		}
	}
	return strings.HasPrefix(s, base64HeaderPrefix) && strings.HasSuffix(s, base64HeaderSuffix)
}

func formatParamHeaderValue(v any) (string, bool) {
	switch val := v.(type) {
	case string:
		return encodeParamHeaderValue(val), true
	case bool:
		return strconv.FormatBool(val), true
	case json.Number:
		return encodeParamHeaderValue(val.String()), true
	case float32:
		return formatFloatHeaderValue(float64(val), 32)
	case float64:
		return formatFloatHeaderValue(val, 64)
	default:
		return formatIntHeaderValue(v)
	}
}

func formatFloatHeaderValue(v float64, bitSize int) (string, bool) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "", false
	}
	return strconv.FormatFloat(v, 'f', -1, bitSize), true
}

func formatIntHeaderValue(v any) (string, bool) {
	switch val := v.(type) {
	case int:
		return strconv.Itoa(val), true
	case int8:
		return strconv.FormatInt(int64(val), 10), true
	case int16:
		return strconv.FormatInt(int64(val), 10), true
	case int32:
		return strconv.FormatInt(int64(val), 10), true
	case int64:
		return strconv.FormatInt(val, 10), true
	case uint:
		return strconv.FormatUint(uint64(val), 10), true
	case uint8:
		return strconv.FormatUint(uint64(val), 10), true
	case uint16:
		return strconv.FormatUint(uint64(val), 10), true
	case uint32:
		return strconv.FormatUint(uint64(val), 10), true
	case uint64:
		return strconv.FormatUint(val, 10), true
	default:
		return "", false
	}
}
