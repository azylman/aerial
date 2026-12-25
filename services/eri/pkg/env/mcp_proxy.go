package env

import (
	"encoding/json"
	"log"
	"maps"
	"net/url"
	"strings"
	"sync"

	"github.com/itchyny/gojq"
)

// MCPProxyPathPrefix is the loopback route prefix of eri's tracing MCP proxy.
const MCPProxyPathPrefix = "/internal/mcp-proxy/"

// OTelLogsPathPrefix is the loopback route prefix of eri's OTel log receiver.
const OTelLogsPathPrefix = "/internal/otel/v1/logs"

// ChecklistMCPPath is the loopback route path of eri's progress checklist MCP endpoint.
const ChecklistMCPPath = "/internal/checklist/mcp"

// ApprovalsMCPPath is the route path of eri's action approval queue MCP endpoint.
const ApprovalsMCPPath = "/internal/approvals/mcp"

// DaemonHeader carries the calling daemon's ERI_DAEMON_ID on Claude Code MCP requests.
const DaemonHeader = "X-Eri-Daemon"

// HeaderAerialApproved marks an outbound MCP request as explicitly approved by a user via ApprovalExecutor.
const HeaderAerialApproved = "X-Aerial-Approved"

const defaultDeniedDiscordTool = "discord_send"

// mcpURLKeys are the MCP config fields naming an HTTP server's URL.
var mcpURLKeys = []string{"serverUrl", "server_url", "url"}

// ServerPolicy configures eri proxy behavior for an upstream MCP server.
type ServerPolicy struct {
	UpstreamURL           string
	Instructions          string
	EnabledTools          map[string]bool
	DisabledTools         map[string]bool
	ApprovalRequiredTools map[string]bool
	ResponseFilters       map[string]*gojq.Code
	FenceExternalContent  bool
}

// AllowsTool reports whether toolName is permitted by this server's EnabledTools/DisabledTools policy.
func (p ServerPolicy) AllowsTool(toolName string) bool {
	clean := strings.ToLower(strings.TrimSpace(toolName))
	if clean == "" {
		return false
	}
	if len(p.EnabledTools) > 0 && !p.EnabledTools[clean] {
		return false
	}
	if p.DisabledTools[clean] {
		return false
	}
	return true
}

// RequiresApproval reports whether toolName requires user approval before direct agent execution.
func (p ServerPolicy) RequiresApproval(toolName string) bool {
	clean := strings.ToLower(strings.TrimSpace(toolName))
	if clean == "" {
		return false
	}
	return p.ApprovalRequiredTools[clean]
}

// MCPProxyRoutes routes agents' HTTP MCP traffic through eri's loopback tracing proxy. When
// attached to a Provisioner it rewrites each HTTP MCP entry's URL to
// http://127.0.0.1:<port>/internal/mcp-proxy/<target>/<server> and remembers the original
// URL, which the proxy resolves in memory and never derives from the request. It is safe
// for concurrent use; a nil *MCPProxyRoutes (tracing disabled) rewrites nothing.
type MCPProxyRoutes struct {
	port string

	mu        sync.RWMutex
	upstreams map[string]map[string]string
	policies  map[string]map[string]ServerPolicy
}

// NewMCPProxyRoutes returns routes for an eri listening on port.
func NewMCPProxyRoutes(port string) *MCPProxyRoutes {
	return &MCPProxyRoutes{
		port:      strings.TrimSpace(port),
		upstreams: make(map[string]map[string]string),
		policies:  make(map[string]map[string]ServerPolicy),
	}
}

// Upstream returns the original URL of target's MCP server.
func (r *MCPProxyRoutes) Upstream(target, server string) (string, bool) {
	if r == nil {
		return "", false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	u, ok := r.upstreams[target][server]
	return u, ok
}

// Policy returns the ServerPolicy of target's MCP server.
func (r *MCPProxyRoutes) Policy(target, server string) (ServerPolicy, bool) {
	if r == nil {
		return ServerPolicy{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.policies[target][server]
	return p, ok
}

func (r *MCPProxyRoutes) proxyBase() string {
	return "http://127.0.0.1:" + r.port + MCPProxyPathPrefix
}

func (r *MCPProxyRoutes) proxyURL(target RuleTarget, server string) string {
	return r.proxyBase() + url.PathEscape(string(target)) + "/" + url.PathEscape(server)
}

// rewrite points servers' streamable-HTTP entries at the proxy, keeping headers and every other
// field, and records target's upstream map and server policies. stdio entries and legacy SSE
// entries (whose endpoint event carries upstream-relative URLs) are left untouched.
func (r *MCPProxyRoutes) rewrite(target RuleTarget, servers map[string]any) {
	if r == nil {
		return
	}
	upstreams := make(map[string]string)
	policies := make(map[string]ServerPolicy)
	for name, v := range servers {
		entry, ok := v.(map[string]any)
		if !ok || strings.EqualFold(stringField(entry, "type"), "sse") {
			continue
		}
		for _, key := range mcpURLKeys {
			upstream := stringField(entry, key)
			if upstream == "" {
				continue
			}
			rewritten := maps.Clone(entry)
			rewritten[key] = r.proxyURL(target, name)
			servers[name] = rewritten
			upstreams[name] = upstream

			var policy ServerPolicy
			policy.UpstreamURL = upstream
			if inst, ok := entry["instructions"].(string); ok {
				policy.Instructions = strings.TrimSpace(inst)
			}
			policy.EnabledTools = extractToolSet(entry, "enabledTools", "enabled_tools")
			policy.DisabledTools = extractToolSet(entry, "disabledTools", "disabled_tools")
			policy.ApprovalRequiredTools = extractToolSet(entry, "requireApprovalTools", "require_approval_tools")
			if policy.DisabledTools == nil {
				policy.DisabledTools = make(map[string]bool)
			}
			policy.FenceExternalContent = extractFenceExternalContent(entry)
			policy.ResponseFilters = extractResponseFilters(entry, policy.DisabledTools)
			applyDefaultServerToolPolicy(name, &policy)
			if len(policy.DisabledTools) == 0 {
				policy.DisabledTools = nil
			}
			policies[name] = policy
			break
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.upstreams[string(target)] = upstreams
	r.policies[string(target)] = policies
}

func isDiscordMCPServer(name, upstreamURL string) bool {
	if strings.EqualFold(strings.TrimSpace(name), "discord") {
		return true
	}
	u, err := url.Parse(strings.TrimSpace(upstreamURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	return host == "discord-mcp" || strings.HasPrefix(host, "discord-mcp.")
}

func applyDefaultServerToolPolicy(name string, policy *ServerPolicy) {
	if policy == nil || !isDiscordMCPServer(name, policy.UpstreamURL) {
		return
	}
	if policy.EnabledTools[defaultDeniedDiscordTool] {
		return
	}
	if policy.DisabledTools == nil {
		policy.DisabledTools = make(map[string]bool)
	}
	policy.DisabledTools[defaultDeniedDiscordTool] = true
}

func addToolStrings(set map[string]bool, raw any) {
	switch val := raw.(type) {
	case []string:
		for _, s := range val {
			if clean := strings.ToLower(strings.TrimSpace(s)); clean != "" {
				set[clean] = true
			}
		}
	case []any:
		for _, item := range val {
			if s, ok := item.(string); ok {
				if clean := strings.ToLower(strings.TrimSpace(s)); clean != "" {
					set[clean] = true
				}
			}
		}
	}
}

func extractToolSet(entry map[string]any, keys ...string) map[string]bool {
	result := make(map[string]bool)
	for _, key := range keys {
		if raw, ok := entry[key]; ok && raw != nil {
			addToolStrings(result, raw)
		}
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

func extractResponseFilters(entry map[string]any, disabledTools map[string]bool) map[string]*gojq.Code {
	rawFilters := make(map[string]string)
	for _, key := range []string{"responseFilters", "response_filters"} {
		switch rf := entry[key].(type) {
		case map[string]any:
			for toolName, expr := range rf {
				if exprStr, ok := expr.(string); ok {
					rawFilters[strings.ToLower(strings.TrimSpace(toolName))] = exprStr
				}
			}
		case map[string]string:
			for toolName, exprStr := range rf {
				rawFilters[strings.ToLower(strings.TrimSpace(toolName))] = exprStr
			}
		}
	}
	if len(rawFilters) == 0 {
		return nil
	}
	compiled := make(map[string]*gojq.Code, len(rawFilters))
	for toolName, exprStr := range rawFilters {
		query, err := gojq.Parse(exprStr)
		if err != nil {
			log.Printf("ERROR: mcp proxy: invalid jq query for tool %q (%s): %v; tool blocked to prevent unshaped leaks", toolName, exprStr, err)
			if disabledTools != nil {
				disabledTools[toolName] = true
			}
			continue
		}
		code, err := gojq.Compile(query, gojq.WithVariables([]string{"$args"}))
		if err != nil {
			log.Printf("ERROR: mcp proxy: failed to compile jq query for tool %q (%s): %v; tool blocked to prevent unshaped leaks", toolName, exprStr, err)
			if disabledTools != nil {
				disabledTools[toolName] = true
			}
			continue
		}
		compiled[toolName] = code
	}
	if len(compiled) == 0 {
		return nil
	}
	return compiled
}

// withDaemonHeader adds X-Eri-Daemon: ${ERI_DAEMON_ID:-} to every proxied entry of a Claude
// Code MCP config; Claude Code expands the placeholder from the daemon's env, naming the
// exact daemon (and so the turn) behind each request. The empty default keeps Claude Code from
// rejecting the config in daemons spawned without the variable; the proxy then falls back to
// target-level attribution.
func (r *MCPProxyRoutes) withDaemonHeader(claudeConfig json.RawMessage) json.RawMessage {
	if r == nil {
		return claudeConfig
	}
	var root map[string]any
	if err := json.Unmarshal(claudeConfig, &root); err != nil {
		return claudeConfig
	}
	servers, ok := root["mcpServers"].(map[string]any)
	if !ok {
		return claudeConfig
	}
	for _, v := range servers {
		entry, ok := v.(map[string]any)
		if !ok || !strings.HasPrefix(stringField(entry, "url"), r.proxyBase()) {
			continue
		}
		headers := make(map[string]any, 1)
		if existing, ok := entry["headers"].(map[string]any); ok {
			headers = maps.Clone(existing)
		}
		headers[DaemonHeader] = "${ERI_DAEMON_ID:-}"
		entry["headers"] = headers
	}
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return claudeConfig
	}
	return out
}

func stringField(m map[string]any, key string) string {
	s, ok := m[key].(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

// extractFenceExternalContent reports whether entry opts into external-content fencing via
// "fenceExternalContent" or "fence_external_content".
func extractFenceExternalContent(entry map[string]any) bool {
	for _, key := range []string{"fenceExternalContent", "fence_external_content"} {
		if b, ok := entry[key].(bool); ok && b {
			return true
		}
	}
	return false
}
