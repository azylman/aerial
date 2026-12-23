package mcp

import (
	"cmp"
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/oops"
	"golang.org/x/sync/errgroup"

	mcpclient "github.com/azylman/aerial/pkg/mcpkit/client"
	"github.com/azylman/aerial/pkg/tracing"
)

// ServerConfig defines the connection parameters for an outbound MCP server.
type ServerConfig struct {
	Name      string            `json:"name"              yaml:"name"`
	ServerURL string            `json:"serverUrl"         yaml:"server_url"`
	Headers   map[string]string `json:"headers,omitempty" yaml:"headers,omitempty"`
}

type serverEntry struct {
	name   string
	client *mcpclient.Client
}

// DefaultDispatcher discovers and dispatches tools across configured
// Streamable-HTTP MCP servers using per-server mcpclient.Client sessions.
type DefaultDispatcher struct {
	servers      []serverEntry
	toolRoutes   map[string]*mcpclient.Client
	toolDescs    map[string]*sdkmcp.Tool
	allowedTools map[string]struct{}
	mu           sync.RWMutex
}

// NewDispatcher constructs a DefaultDispatcher with an optional allowed-tools
// allowlist. When client is nil, an OTel-instrumented HTTP client with a 15s
// timeout is used.
func NewDispatcher(servers []ServerConfig, client *http.Client, allowedTools ...[]string) *DefaultDispatcher {
	if client == nil {
		client = tracing.Client(&http.Client{Timeout: 15 * time.Second})
	}

	var allowed map[string]struct{}
	if len(allowedTools) > 0 && len(allowedTools[0]) > 0 {
		allowed = make(map[string]struct{}, len(allowedTools[0]))
		for _, name := range allowedTools[0] {
			if trimmed := strings.TrimSpace(name); trimmed != "" {
				allowed[trimmed] = struct{}{}
			}
		}
	}

	entries := make([]serverEntry, 0, len(servers))
	for _, srv := range servers {
		endpoint := strings.TrimSpace(srv.ServerURL)
		if endpoint == "" {
			continue
		}
		var opts []mcpclient.ClientOption
		if len(srv.Headers) > 0 {
			opts = append(opts, mcpclient.WithHeaders(srv.Headers))
		}
		entries = append(entries, serverEntry{
			name:   srv.Name,
			client: mcpclient.NewClient(endpoint, "aerial", client, opts...),
		})
	}

	return &DefaultDispatcher{
		servers:      entries,
		toolRoutes:   make(map[string]*mcpclient.Client),
		toolDescs:    make(map[string]*sdkmcp.Tool),
		allowedTools: allowed,
	}
}

func (d *DefaultDispatcher) isAllowed(name string) bool {
	if len(d.allowedTools) == 0 {
		return true
	}
	_, ok := d.allowedTools[name]
	return ok
}

// Prime concurrently discovers tools from all configured MCP servers and
// records routes for allowed tools. Per-server discovery failures are logged
// as warnings without failing Prime.
func (d *DefaultDispatcher) Prime(ctx context.Context) error {
	g, gctx := errgroup.WithContext(ctx)
	for _, srv := range d.servers {
		g.Go(func() error {
			tools, err := srv.client.ListTools(gctx)
			if err != nil {
				log.Printf("[MCP] Warning: failed to list tools from %s: %v", srv.name, err)
				return nil
			}
			d.mu.Lock()
			for _, tool := range tools {
				if tool != nil && tool.Name != "" && d.isAllowed(tool.Name) {
					d.toolRoutes[tool.Name] = srv.client
					d.toolDescs[tool.Name] = tool
				}
			}
			d.mu.Unlock()
			return nil
		})
	}
	return g.Wait()
}

// ListTools returns discovered allowed MCP tool descriptors sorted deterministically
// by name, calling Prime if no tools have been cached yet.
func (d *DefaultDispatcher) ListTools(ctx context.Context) ([]*sdkmcp.Tool, error) {
	d.mu.RLock()
	empty := len(d.toolDescs) == 0
	d.mu.RUnlock()

	if empty {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := d.Prime(ctx); err != nil {
			return nil, err
		}
	}

	d.mu.RLock()
	tools := make([]*sdkmcp.Tool, 0, len(d.toolDescs))
	for _, tool := range d.toolDescs {
		if tool != nil && d.isAllowed(tool.Name) {
			tools = append(tools, tool)
		}
	}
	d.mu.RUnlock()

	slices.SortFunc(tools, func(a, b *sdkmcp.Tool) int {
		return cmp.Compare(a.Name, b.Name)
	})
	return tools, nil
}

// Execute invokes the named tool on the MCP server that provides it, performing
// just-in-time tool discovery if the route has not yet been primed.
func (d *DefaultDispatcher) Execute(ctx context.Context, name string, args map[string]any) (string, error) {
	if !d.isAllowed(name) {
		return "", oops.In(errDomain).Errorf("tool %q is not allowed", name)
	}

	d.mu.RLock()
	client := d.toolRoutes[name]
	d.mu.RUnlock()

	if client == nil {
		client = d.discoverTool(ctx, name)
	}
	if client == nil {
		return "", oops.In(errDomain).Errorf("unknown tool %q", name)
	}
	return client.CallTool(ctx, name, args)
}

func (d *DefaultDispatcher) discoverTool(ctx context.Context, name string) *mcpclient.Client {
	for _, srv := range d.servers {
		tools, err := srv.client.ListTools(ctx)
		if err != nil {
			log.Printf("[MCP] Warning: failed to list tools from %s: %v", srv.name, err)
			continue
		}
		var matched *mcpclient.Client
		d.mu.Lock()
		for _, tool := range tools {
			if tool == nil || tool.Name == "" || !d.isAllowed(tool.Name) {
				continue
			}
			d.toolRoutes[tool.Name] = srv.client
			d.toolDescs[tool.Name] = tool
			if tool.Name == name {
				matched = srv.client
			}
		}
		d.mu.Unlock()
		if matched != nil {
			return matched
		}
	}
	return nil
}

// Close closes all underlying per-server MCP client sessions.
func (d *DefaultDispatcher) Close() error {
	errs := make([]error, 0, len(d.servers))
	for _, srv := range d.servers {
		if err := srv.client.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
