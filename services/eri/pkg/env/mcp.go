package env

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/services/eri/pkg/config"
)

// ProfileRuntimePrefix prefixes isolated tool-profile runtime directories under <dataDir>/runtimes/.
const ProfileRuntimePrefix = "profile-"

// ProfileRuntimeTarget returns the RuleTarget name for a named tool profile runtime.
func ProfileRuntimeTarget(name string) RuleTarget {
	return RuleTarget(ProfileRuntimePrefix + name)
}

// IsProfileRuntimeHome reports whether runtimeHome points at a profile-<name> runtime directory.
func IsProfileRuntimeHome(runtimeHome string) bool {
	return strings.HasPrefix(filepath.Base(filepath.Clean(runtimeHome)), ProfileRuntimePrefix)
}

// ProfileRuntimeHomeDir returns the isolated runtime home directory for a named tool profile.
func (p *Provisioner) ProfileRuntimeHomeDir(name string) string {
	return p.runtimeHomeDir(ProfileRuntimeTarget(name))
}

func selectTargetServers(cur *config.ConfigData, target RuleTarget) []map[string]json.RawMessage {
	if target == TargetEphemeral {
		if cur.McpServers.Ephemeral != nil {
			return []map[string]json.RawMessage{cur.McpServers.Ephemeral}
		}
		return nil
	}

	var targetServers []map[string]json.RawMessage
	if cur.McpServers.Common != nil {
		targetServers = append(targetServers, cur.McpServers.Common)
	}
	switch target {
	case TargetDiscord:
		if cur.McpServers.Discord != nil {
			targetServers = append(targetServers, cur.McpServers.Discord)
		}
	case TargetVoice:
		if cur.McpServers.Voice != nil {
			targetServers = append(targetServers, cur.McpServers.Voice)
		}
	case TargetEphemeral:
	}
	return targetServers
}

func overlayConfigMCPServers(cfg *config.Config, target RuleTarget, mergedServers map[string]any) {
	if cfg == nil {
		return
	}
	cur := cfg.Current()
	targetServers := selectTargetServers(cur, target)

	for _, srvMap := range targetServers {
		for k, v := range srvMap {
			var parsedVal any
			if err := json.Unmarshal(v, &parsedVal); err == nil {
				mergedServers[k] = parsedVal
			} else {
				mergedServers[k] = v
			}
		}
	}
}

// ResolvedMCPServer describes a resolved Streamable-HTTP MCP server and its tool policy.
type ResolvedMCPServer struct {
	Name      string
	ServerURL string
	Headers   map[string]string
	Policy    ServerPolicy
}

// coreMCPServer describes a secret-free built-in MCP server that ships with Aerial Core.
type coreMCPServer struct {
	Name                 string
	ServerURL            string
	Targets              []RuleTarget
	RequireApprovalTools []string
}

// coreMCPRegistry declares secret-free built-in MCP servers registered automatically at runtime
// so existing adopters receive new core servers on upgrade without editing config.yaml.
// Explicit config.yaml entries override these defaults, and {"disabled": true} opts out.
var coreMCPRegistry = []coreMCPServer{
	{
		Name:      "updates",
		ServerURL: "http://setup-wizard.default.svc.cluster.local:8090/mcp",
		Targets:   []RuleTarget{TargetDiscord},
		RequireApprovalTools: []string{
			"updates_request_update",
			"updates_cancel_request",
		},
	},
}

func hasMCPServerKey(servers map[string]any, name string) bool {
	if _, exists := servers[name]; exists {
		return true
	}
	for k := range servers {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

func isDisabledMCPEntry(v any) bool {
	entry, ok := v.(map[string]any)
	if !ok {
		return false
	}
	disabled, ok := entry["disabled"].(bool)
	return ok && disabled
}

func applyCoreMCPDefaults(target RuleTarget, mergedServers map[string]any) {
	for _, srv := range coreMCPRegistry {
		if !slices.Contains(srv.Targets, target) {
			continue
		}
		if hasMCPServerKey(mergedServers, srv.Name) {
			continue
		}
		entry := map[string]any{
			mcpKeyType: mcpTypeHTTP,
			mcpKeyURL:  srv.ServerURL,
		}
		if len(srv.RequireApprovalTools) > 0 {
			entry["requireApprovalTools"] = append([]string(nil), srv.RequireApprovalTools...)
		}
		mergedServers[srv.Name] = entry
	}
}

func stripDisabledMCPServers(mergedServers map[string]any) {
	for name, v := range mergedServers {
		if isDisabledMCPEntry(v) {
			delete(mergedServers, name)
		}
	}
}

// ResolveDiscordMCPServers returns the merged Discord Streamable-HTTP MCP servers
// (from config.yaml McpServers.Common and McpServers.Discord overlaid on coreMCPRegistry defaults,
// honoring {"disabled": true} tombstones) with each server's ServerURL, Headers, and ServerPolicy
// (EnabledTools/DisabledTools/ApprovalRequiredTools), excluding stdio/SSE entries and internal
// approvals/checklist servers.
func ResolveDiscordMCPServers(cfg *config.Config) map[string]ResolvedMCPServer {
	mergedServers := make(map[string]any)
	overlayConfigMCPServers(cfg, TargetDiscord, mergedServers)
	applyCoreMCPDefaults(TargetDiscord, mergedServers)
	stripDisabledMCPServers(mergedServers)

	resolved := make(map[string]ResolvedMCPServer, len(mergedServers))
	for name, v := range mergedServers {
		if strings.EqualFold(name, "approvals") || strings.EqualFold(name, "checklist") {
			continue
		}
		entry, ok := v.(map[string]any)
		if !ok {
			continue
		}
		if stringField(entry, mcpKeyCommand) != "" || strings.EqualFold(stringField(entry, mcpKeyType), "sse") {
			continue
		}
		var serverURL string
		for _, key := range mcpURLKeys {
			if u := stringField(entry, key); u != "" {
				serverURL = u
				break
			}
		}
		if serverURL == "" {
			continue
		}
		// FenceExternalContent is deliberately not populated here: approved actions call upstream
		// directly (ApprovalExecutor) and are not fenced; only the eri MCP proxy path fences.
		policy := ServerPolicy{
			UpstreamURL:           serverURL,
			EnabledTools:          extractToolSet(entry, "enabledTools", "enabled_tools"),
			DisabledTools:         extractToolSet(entry, "disabledTools", "disabled_tools"),
			ApprovalRequiredTools: extractToolSet(entry, "requireApprovalTools", "require_approval_tools"),
		}
		applyDefaultServerToolPolicy(name, &policy)
		resolved[name] = ResolvedMCPServer{
			Name:      name,
			ServerURL: serverURL,
			Headers:   extractMCPHeaders(entry, serverURL, ""),
			Policy:    policy,
		}
	}
	return resolved
}

// StripProxyPolicyFields removes loopback proxy policy configuration fields from servers
// so clients like agy do not receive unknown proxy-only keys.
func StripProxyPolicyFields(servers map[string]any) {
	for name, v := range servers {
		entry, ok := v.(map[string]any)
		if !ok {
			continue
		}
		delete(entry, "instructions")
		delete(entry, "disabled")
		delete(entry, "enabledTools")
		delete(entry, "enabled_tools")
		delete(entry, "disabledTools")
		delete(entry, "disabled_tools")
		delete(entry, "requireApprovalTools")
		delete(entry, "require_approval_tools")
		delete(entry, "responseFilters")
		delete(entry, "fenceExternalContent")
		delete(entry, "fence_external_content")
		delete(entry, "response_filters")
		servers[name] = entry
	}
}

func isEnforceableVoiceMCPServer(entry map[string]any) bool {
	if stringField(entry, "command") != "" || strings.EqualFold(stringField(entry, "type"), "sse") {
		return false
	}
	for _, key := range mcpURLKeys {
		if stringField(entry, key) != "" {
			return true
		}
	}
	return false
}

func applyAllowedTools(mergedServers map[string]any, allowedTools []string) {
	if allowedTools == nil {
		return
	}

	allowedSet := make(map[string]bool)
	var normalized []string
	for _, t := range allowedTools {
		if clean := strings.ToLower(strings.TrimSpace(t)); clean != "" && !allowedSet[clean] {
			allowedSet[clean] = true
			normalized = append(normalized, clean)
		}
	}
	if len(normalized) == 0 {
		clear(mergedServers)
		return
	}
	sort.Strings(normalized)

	for name, v := range mergedServers {
		entry, ok := v.(map[string]any)
		if !ok || !isEnforceableVoiceMCPServer(entry) {
			if ok {
				log.Printf("dropping MCP server %q: cannot enforce allowed tools on non-streamable-http server", name)
			}
			delete(mergedServers, name)
			continue
		}
		entry = maps.Clone(entry)
		existing := extractToolSet(entry, "enabledTools", "enabled_tools")
		delete(entry, "enabled_tools")

		if len(existing) > 0 {
			var intersected []string
			for tool := range existing {
				if allowedSet[tool] {
					intersected = append(intersected, tool)
				}
			}
			if len(intersected) == 0 {
				delete(mergedServers, name)
				continue
			}
			sort.Strings(intersected)
			entry["enabledTools"] = intersected
		} else {
			entry["enabledTools"] = append([]string(nil), normalized...)
		}
		mergedServers[name] = entry
	}
}

// LoadTargetMCPConfig constructs the merged MCP configuration partitioned for target runtime.
// Headers are emitted verbatim with the credentials declared in config. Server URLs are too,
// unless MCP tracing is enabled (WithMCPProxy): then HTTP servers point at eri's loopback
// proxy, which forwards to the original URL.
func (p *Provisioner) LoadTargetMCPConfig(cfg *config.Config, target RuleTarget) json.RawMessage {
	mergedServers := make(map[string]any)

	// Overlay custom MCP servers from config.yaml, then fill in secret-free core defaults.
	overlayConfigMCPServers(cfg, target, mergedServers)
	applyCoreMCPDefaults(target, mergedServers)
	if target == TargetVoice && cfg != nil && cfg.Current() != nil {
		applyAllowedTools(mergedServers, cfg.Current().VoiceAllowedTools())
	}
	if target == TargetDiscord && p != nil && p.mcpProxy != nil && p.mcpProxy.port != "" {
		if _, exists := mergedServers["checklist"]; !exists {
			mergedServers["checklist"] = map[string]any{
				mcpKeyType: mcpTypeHTTP,
				mcpKeyURL:  "http://127.0.0.1:" + p.mcpProxy.port + ChecklistMCPPath,
			}
		}
	}
	if target == TargetDiscord && p != nil && p.approvalsURL != "" {
		if _, exists := mergedServers["approvals"]; !exists {
			mergedServers["approvals"] = map[string]any{
				mcpKeyType: mcpTypeHTTP,
				mcpKeyURL:  p.approvalsURL + ApprovalsMCPPath,
			}
		}
	}
	stripDisabledMCPServers(mergedServers)
	if p != nil {
		p.mcpProxy.rewrite(target, mergedServers)
	}
	StripProxyPolicyFields(mergedServers)

	finalConfig := map[string]any{
		mcpKeyMCPServers: mergedServers,
	}

	outBytes, err := json.Marshal(finalConfig)
	if err != nil {
		log.Printf("Error marshaling merged MCP config: %v", err)
		return json.RawMessage(`{"mcpServers":{}}`)
	}

	return json.RawMessage(outBytes)
}

// LoadProfileMCPConfig constructs the filtered MCP configuration for a named tool profile.
// It overlays common and discord MCP servers (without auto-injecting coreMCPRegistry defaults,
// keeping isolated profiles least-privilege unless a server is declared in config.yaml), injects
// the loopback escalate server when the proxy port is configured, enforces profile.AllowedTools
// (failing closed on unknown profiles or nil/empty allowlists), strips disabled servers, rewrites
// through mcpProxy under profile-<name>, and strips proxy policy fields.
func (p *Provisioner) LoadProfileMCPConfig(cfg *config.Config, profileName string) json.RawMessage {
	if cfg == nil || cfg.Current() == nil {
		return json.RawMessage(`{"mcpServers":{}}`)
	}
	profile, ok := cfg.Current().ToolProfile(profileName)
	if !ok {
		return json.RawMessage(`{"mcpServers":{}}`)
	}

	mergedServers := make(map[string]any)
	overlayConfigMCPServers(cfg, TargetDiscord, mergedServers)
	if p != nil && p.mcpProxy != nil && p.mcpProxy.port != "" {
		if _, exists := mergedServers["escalate"]; !exists {
			mergedServers["escalate"] = map[string]any{
				mcpKeyType: mcpTypeHTTP,
				mcpKeyURL:  "http://127.0.0.1:" + p.mcpProxy.port + eriwire.EscalateMCPPath,
			}
		}
	}
	allowed := profile.AllowedTools
	if allowed == nil {
		// Fail closed: an omitted allowed_tools list on an isolated profile exposes zero MCP tools.
		allowed = []string{}
	}
	applyAllowedTools(mergedServers, allowed)
	stripDisabledMCPServers(mergedServers)
	if p != nil {
		p.mcpProxy.rewrite(ProfileRuntimeTarget(profileName), mergedServers)
	}
	StripProxyPolicyFields(mergedServers)

	outBytes, err := json.Marshal(map[string]any{
		mcpKeyMCPServers: mergedServers,
	})
	if err != nil {
		log.Printf("Error marshaling profile %q MCP config: %v", profileName, err)
		return json.RawMessage(`{"mcpServers":{}}`)
	}
	return json.RawMessage(outBytes)
}

// ConvertMCPConfigForClaude transforms an agy MCP config JSON message into Claude Code mcp_config.json format.
// Specifically, under "mcpServers", entries with "serverUrl" are transformed to {"type": "http", "url": serverUrl}
// while preserving stdio servers (command, args, env) and any existing fields.
func ConvertMCPConfigForClaude(rawConfig json.RawMessage) json.RawMessage {
	if len(rawConfig) == 0 {
		return json.RawMessage(`{"mcpServers":{}}`)
	}
	var root map[string]any
	if err := json.Unmarshal(rawConfig, &root); err != nil {
		return rawConfig
	}
	servers, ok := root["mcpServers"].(map[string]any)
	if !ok {
		return rawConfig
	}
	newServers := make(map[string]any, len(servers))
	for name, srvVal := range servers {
		srvMap, ok := srvVal.(map[string]any)
		if !ok {
			newServers[name] = srvVal
			continue
		}
		newMap := make(map[string]any, len(srvMap))
		maps.Copy(newMap, srvMap)
		delete(newMap, "disabledTools")
		delete(newMap, "disabled_tools")
		delete(newMap, "enabledTools")
		delete(newMap, "enabled_tools")
		delete(newMap, "requireApprovalTools")
		delete(newMap, "require_approval_tools")
		delete(newMap, "instructions")
		delete(newMap, "responseFilters")
		delete(newMap, "response_filters")
		delete(newMap, "fenceExternalContent")
		delete(newMap, "fence_external_content")
		var serverURL string
		if u, ok := newMap["serverUrl"].(string); ok && u != "" {
			serverURL = u
		} else if u, ok := newMap["server_url"].(string); ok && u != "" {
			serverURL = u
		}
		if serverURL != "" {
			delete(newMap, "serverUrl")
			delete(newMap, "server_url")
			newMap["type"] = "http"
			newMap["url"] = serverURL
		}
		newServers[name] = newMap
	}
	root["mcpServers"] = newServers
	outBytes, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return rawConfig
	}
	return json.RawMessage(outBytes)
}

const (
	nullLiteral = "null"
)

// EnsureTargetClaudeMcpConfig writes raw JSON configuration into <claudeDir>/mcp_config.json,
// converting HTTP servers to Claude format.
func (p *Provisioner) EnsureTargetClaudeMcpConfig(claudeDir string, rawConfig json.RawMessage) error {
	if p == nil || claudeDir == "" || len(rawConfig) == 0 {
		return nil
	}
	trimmed := strings.TrimSpace(string(rawConfig))
	if trimmed == "" || trimmed == `""` || trimmed == nullLiteral {
		return nil
	}
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to create claude directory %s", claudeDir)
	}
	claudeConfig := p.mcpProxy.withDaemonHeader(ConvertMCPConfigForClaude(rawConfig))
	targetPath := filepath.Join(claudeDir, "mcp_config.json")
	return p.writeAtomic(targetPath, string(claudeConfig))
}

func formatCodexServerURL(b *strings.Builder, serverURL string, srvMap map[string]any, proxyBase string) {
	fmt.Fprintf(b, "url = %q\n", serverURL)

	var headers map[string]any
	if h, ok := srvMap["http_headers"].(map[string]any); ok {
		headers = h
	} else if h, ok := srvMap["headers"].(map[string]any); ok {
		headers = h
	}

	if len(headers) > 0 {
		hKeys := make([]string, 0, len(headers))
		for k := range headers {
			hKeys = append(hKeys, k)
		}
		sort.Strings(hKeys)
		pairs := make([]string, 0, len(hKeys))
		for _, k := range hKeys {
			pairs = append(pairs, fmt.Sprintf("%q = %q", k, fmt.Sprint(headers[k])))
		}
		fmt.Fprintf(b, "http_headers = { %s }\n", strings.Join(pairs, ", "))
	}

	if proxyBase != "" && strings.HasPrefix(serverURL, proxyBase) {
		b.WriteString("env_http_headers = { \"X-Eri-Daemon\" = \"ERI_DAEMON_ID\" }\n")
	}
}

func isBareTOMLKey(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			continue
		}
		return false
	}
	return true
}

func formatTOMLKey(key string) string {
	if isBareTOMLKey(key) {
		return key
	}
	return fmt.Sprintf("%q", key)
}

func formatCodexServerCommand(b *strings.Builder, name string, srvMap map[string]any) {
	cmd := fmt.Sprint(srvMap["command"])
	if srvMap["command"] == nil {
		cmd = ""
	}
	fmt.Fprintf(b, "command = %q\n", cmd)

	var argsList []string
	if argsSlice, ok := srvMap["args"].([]any); ok {
		for _, a := range argsSlice {
			argsList = append(argsList, fmt.Sprintf("%q", fmt.Sprint(a)))
		}
	}
	fmt.Fprintf(b, "args = [%s]\n", strings.Join(argsList, ", "))

	envMap, ok := srvMap["env"].(map[string]any)
	if !ok || len(envMap) == 0 {
		return
	}
	eKeys := make([]string, 0, len(envMap))
	for k := range envMap {
		eKeys = append(eKeys, k)
	}
	sort.Strings(eKeys)

	fmt.Fprintf(b, "\n[mcp_servers.%s.env]\n", formatTOMLKey(name))
	for _, k := range eKeys {
		fmt.Fprintf(b, "%s = %q\n", formatTOMLKey(k), fmt.Sprint(envMap[k]))
	}
}

// FormatCodexConfigTOML transforms an agy/claude MCP config JSON message into Codex config.toml format.
func FormatCodexConfigTOML(rawConfig json.RawMessage, proxyBase string, target ...string) string {
	var b strings.Builder
	b.WriteString("[features]\nhooks = true\n")

	if pb := strings.TrimSpace(proxyBase); pb != "" {
		endpoint := deriveCodexOTelEndpoint(rawConfig, pb, target...)
		b.WriteString("\n[otel]\n")
		b.WriteString("log_user_prompt = false\n")
		b.WriteString("log_agent_responses = false\n")
		b.WriteString("log_sse_deltas = false\n")
		b.WriteString("log_guardian_assessments = false\n")
		b.WriteString("tool_result = { max_bytes = 0 }\n")
		fmt.Fprintf(&b, "exporter = { otlp-http = { endpoint = %q, protocol = \"json\" } }\n", endpoint)
	}

	if len(rawConfig) == 0 {
		return b.String()
	}
	trimmed := strings.TrimSpace(string(rawConfig))
	if trimmed == "" || trimmed == `""` || trimmed == nullLiteral {
		return b.String()
	}

	configBytes := rawConfig
	var strVal string
	if err := json.Unmarshal(rawConfig, &strVal); err == nil && strVal != "" {
		configBytes = []byte(strVal)
	}

	var root map[string]any
	if err := json.Unmarshal(configBytes, &root); err != nil {
		return b.String()
	}

	servers, ok := root["mcpServers"].(map[string]any)
	if !ok || len(servers) == 0 {
		return b.String()
	}

	names := make([]string, 0, len(servers))
	for name := range servers {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		srvMap, ok := servers[name].(map[string]any)
		if !ok {
			continue
		}

		var serverURL string
		for _, k := range mcpURLKeys {
			if u, ok := srvMap[k].(string); ok && strings.TrimSpace(u) != "" {
				serverURL = strings.TrimSpace(u)
				break
			}
		}

		fmt.Fprintf(&b, "\n[mcp_servers.%s]\n", formatTOMLKey(name))
		if serverURL != "" {
			formatCodexServerURL(&b, serverURL, srvMap, proxyBase)
		} else {
			formatCodexServerCommand(&b, name, srvMap)
		}
	}

	return b.String()
}

func deriveCodexOTelEndpoint(rawConfig json.RawMessage, proxyBase string, target ...string) string {
	pb := strings.TrimSpace(proxyBase)
	if pb == "" {
		return ""
	}
	origin := extractProxyOrigin(pb)

	var targetSegment string
	if len(target) > 0 && strings.TrimSpace(target[0]) != "" {
		targetSegment = strings.TrimSpace(target[0])
	}
	if targetSegment == "" {
		trimmedPB := strings.TrimRight(pb, "/")
		for _, known := range []string{"discord", "voice", "ephemeral"} {
			if strings.HasSuffix(trimmedPB, "/"+known) {
				targetSegment = known
				break
			}
		}
	}
	if targetSegment == "" {
		targetSegment = extractTargetFromRawMCPConfig(rawConfig)
	}

	endpoint := origin + OTelLogsPathPrefix
	if targetSegment != "" {
		endpoint += "/" + url.PathEscape(targetSegment)
	}
	return endpoint
}

func extractProxyOrigin(pb string) string {
	if u, err := url.Parse(pb); err == nil && u.Scheme != "" && u.Host != "" {
		return u.Scheme + "://" + u.Host
	}
	return strings.TrimRight(pb, "/")
}

func extractTargetFromRawMCPConfig(rawConfig json.RawMessage) string {
	servers := parseRawMCPServers(rawConfig)
	for _, srv := range servers {
		srvMap, ok := srv.(map[string]any)
		if !ok {
			continue
		}
		for _, k := range mcpURLKeys {
			u, ok := srvMap[k].(string)
			if !ok || u == "" {
				continue
			}
			idx := strings.Index(u, MCPProxyPathPrefix)
			if idx == -1 {
				continue
			}
			rest := strings.TrimPrefix(u[idx:], MCPProxyPathPrefix)
			parts := strings.Split(rest, "/")
			if len(parts) > 0 && parts[0] != "" {
				return parts[0]
			}
		}
	}
	return ""
}

const (
	mcpKeyType       = "type"
	mcpTypeHTTP      = "http"
	mcpKeyURL        = "url"
	mcpKeyCommand    = "command"
	mcpKeyHooks      = "hooks"
	mcpKeyMCPServers = "mcpServers"
)

func (p *Provisioner) writeTargetConfigFile(targetDir, fileName string, rawConfig json.RawMessage, formatFn func(raw json.RawMessage, proxyBase string) string) error {
	if p == nil || targetDir == "" || len(rawConfig) == 0 {
		return nil
	}
	trimmed := strings.TrimSpace(string(rawConfig))
	if trimmed == "" || trimmed == `""` || trimmed == nullLiteral {
		return nil
	}
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to create directory %s", targetDir)
	}
	var proxyBase string
	if p.mcpProxy != nil {
		proxyBase = p.mcpProxy.proxyBase()
	}
	content := formatFn(rawConfig, proxyBase)
	return p.writeAtomic(filepath.Join(targetDir, fileName), content)
}

// EnsureTargetCodexConfigTOML writes TOML configuration into <codexDir>/config.toml.
func (p *Provisioner) EnsureTargetCodexConfigTOML(codexDir string, rawConfig json.RawMessage) error {
	if p == nil || codexDir == "" {
		return nil
	}
	var proxyBase string
	if p.mcpProxy != nil {
		proxyBase = p.mcpProxy.proxyBase()
	}
	trimmed := strings.TrimSpace(string(rawConfig))
	if (len(rawConfig) == 0 || trimmed == "" || trimmed == `""` || trimmed == nullLiteral) && proxyBase == "" {
		return nil
	}
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to create codex directory %s", codexDir)
	}
	var target string
	base := filepath.Base(filepath.Dir(codexDir))
	if base == string(TargetDiscord) || base == string(TargetVoice) || base == string(TargetEphemeral) || strings.HasPrefix(base, ProfileRuntimePrefix) {
		target = base
	}
	content := FormatCodexConfigTOML(rawConfig, proxyBase, target)
	return p.writeAtomic(filepath.Join(codexDir, "config.toml"), content)
}

func extractMCPHeaders(srvMap map[string]any, serverURL, proxyBase string) map[string]string {
	headers := make(map[string]string)
	if h, ok := srvMap["http_headers"].(map[string]any); ok {
		for k, v := range h {
			headers[k] = fmt.Sprint(v)
		}
	} else if h, ok := srvMap["headers"].(map[string]any); ok {
		for k, v := range h {
			headers[k] = fmt.Sprint(v)
		}
	}
	if proxyBase != "" && strings.HasPrefix(serverURL, proxyBase) {
		headers["X-Eri-Daemon"] = "${ERI_DAEMON_ID:-}"
	}
	return headers
}

func extractMCPStdio(srvMap map[string]any) (string, []string, map[string]string) {
	var cmd string
	if srvMap[mcpKeyCommand] != nil {
		cmd = fmt.Sprint(srvMap[mcpKeyCommand])
	}
	args := make([]string, 0)
	if argsSlice, ok := srvMap["args"].([]any); ok {
		for _, a := range argsSlice {
			args = append(args, fmt.Sprint(a))
		}
	}
	env := make(map[string]string)
	if envMap, ok := srvMap["env"].(map[string]any); ok {
		for k, v := range envMap {
			env[k] = fmt.Sprint(v)
		}
	}
	return cmd, args, env
}

func formatMuseServerEntry(srvMap map[string]any, proxyBase string) map[string]any {
	var serverURL string
	for _, k := range mcpURLKeys {
		if u, ok := srvMap[k].(string); ok && strings.TrimSpace(u) != "" {
			serverURL = strings.TrimSpace(u)
			break
		}
	}
	if serverURL != "" {
		return map[string]any{
			mcpKeyType: "streamable-http",
			"url":      serverURL,
			"headers":  extractMCPHeaders(srvMap, serverURL, proxyBase),
		}
	}
	cmd, args, env := extractMCPStdio(srvMap)
	return map[string]any{
		mcpKeyType:    "stdio",
		mcpKeyCommand: cmd,
		"args":        args,
		"env":         env,
	}
}

func parseRawMCPServers(rawConfig json.RawMessage) map[string]any {
	if len(rawConfig) == 0 {
		return nil
	}
	configBytes := rawConfig
	var strVal string
	if err := json.Unmarshal(rawConfig, &strVal); err == nil && strVal != "" {
		configBytes = []byte(strVal)
	}
	var root map[string]any
	if err := json.Unmarshal(configBytes, &root); err != nil || root == nil {
		return nil
	}
	rawServers, ok := root[mcpKeyMCPServers].(map[string]any)
	if !ok {
		return nil
	}
	return rawServers
}

// FormatMuseSettingsJSON transforms an agy/claude MCP config JSON message into Muse settings.json format.
func FormatMuseSettingsJSON(rawConfig json.RawMessage, proxyBase string) string {
	rawServers := parseRawMCPServers(rawConfig)
	serversMap := make(map[string]any)

	names := make([]string, 0, len(rawServers))
	for name := range rawServers {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		srvMap, ok := rawServers[name].(map[string]any)
		if !ok {
			continue
		}
		serversMap[name] = formatMuseServerEntry(srvMap, proxyBase)
	}

	settings := map[string]any{
		"schema_version": 1,
		mcpKeyMCPServers: serversMap,
		mcpKeyHooks:      defaultMuseHooks(),
	}

	outBytes, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(outBytes)
}

// EnsureTargetMuseSettingsJSON writes JSON configuration into <museConfigDir>/settings.json.
func (p *Provisioner) EnsureTargetMuseSettingsJSON(museConfigDir string, rawConfig json.RawMessage) error {
	return p.writeTargetConfigFile(museConfigDir, "settings.json", rawConfig, FormatMuseSettingsJSON)
}

// SyncMCP writes target-partitioned agy and Claude Code mcp_config.json files, carrying each
// server's upstream URL and headers as declared, into:
// 1. Primary ~/.gemini/config/mcp_config.json
// 2. Discord runtime <dataDir>/runtimes/discord/.gemini/config/mcp_config.json
// 3. Voice runtime <dataDir>/runtimes/voice/.gemini/config/mcp_config.json
// 4. Ephemeral runtime <dataDir>/runtimes/ephemeral/.gemini/config/mcp_config.json
func (p *Provisioner) SyncMCP(ctx context.Context, cfg *config.Config) error {
	if p == nil {
		return nil
	}

	discordConfig := p.LoadTargetMCPConfig(cfg, TargetDiscord)
	voiceConfig := p.LoadTargetMCPConfig(cfg, TargetVoice)
	ephemeralConfig := p.LoadTargetMCPConfig(cfg, TargetEphemeral)

	if p.homeDir != "" {
		if err := p.EnsureTargetMcpConfig(filepath.Join(p.homeDir, ".gemini"), discordConfig); err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to sync primary mcp config")
		}
		if err := p.EnsureTargetClaudeMcpConfig(filepath.Join(p.homeDir, ".claude"), discordConfig); err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to sync primary claude mcp config")
		}
		if err := p.EnsureTargetCodexConfigTOML(filepath.Join(p.homeDir, ".codex"), discordConfig); err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to sync primary codex config")
		}
		if err := p.EnsureTargetMuseSettingsJSON(filepath.Join(p.homeDir, ".config", "muse"), discordConfig); err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to sync primary muse config")
		}
	}

	if p.dataDir == "" {
		return nil
	}
	configs := map[RuleTarget]json.RawMessage{
		TargetDiscord:   discordConfig,
		TargetVoice:     voiceConfig,
		TargetEphemeral: ephemeralConfig,
	}
	for _, target := range allRuntimeTargets {
		geminiDir := filepath.Join(p.runtimeHomeDir(target), ".gemini")
		if err := p.EnsureTargetMcpConfig(geminiDir, configs[target]); err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to sync %s runtime mcp config", target)
		}
		claudeDir := filepath.Join(p.runtimeHomeDir(target), ".claude")
		if err := p.EnsureTargetClaudeMcpConfig(claudeDir, configs[target]); err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to sync %s runtime claude mcp config", target)
		}
		codexDir := filepath.Join(p.runtimeHomeDir(target), ".codex")
		if err := p.EnsureTargetCodexConfigTOML(codexDir, configs[target]); err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to sync %s runtime codex config", target)
		}
		museDir := filepath.Join(p.runtimeHomeDir(target), ".config", "muse")
		if err := p.EnsureTargetMuseSettingsJSON(museDir, configs[target]); err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to sync %s runtime muse config", target)
		}
	}
	return p.syncProfileRuntimes(cfg)
}

func (p *Provisioner) syncProfileRuntimes(cfg *config.Config) error {
	if cfg == nil || cfg.Current() == nil {
		return nil
	}
	hooksJSONContent, hooksDir := p.resolveHooksSource()
	for _, name := range cfg.Current().ToolProfileNames() {
		if err := p.syncProfileRuntime(cfg, name, hooksJSONContent, hooksDir); err != nil {
			return err
		}
	}
	return nil
}

func (p *Provisioner) syncProfileRuntime(cfg *config.Config, profileName, hooksJSONContent, hooksDir string) error {
	profileHome := p.ProfileRuntimeHomeDir(profileName)
	profileConfig := p.LoadProfileMCPConfig(cfg, profileName)

	p.syncProfileRules(profileName, profileHome)
	if p.homeDir != "" {
		p.provisionRuntimeSharedAssets(profileHome)
	}

	geminiDir := filepath.Join(profileHome, ".gemini")
	if err := p.EnsureTargetMcpConfig(geminiDir, profileConfig); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to sync profile %s runtime mcp config", profileName)
	}
	claudeDir := filepath.Join(profileHome, ".claude")
	if err := p.EnsureTargetClaudeMcpConfig(claudeDir, profileConfig); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to sync profile %s runtime claude mcp config", profileName)
	}
	codexDir := filepath.Join(profileHome, ".codex")
	if err := p.EnsureTargetCodexConfigTOML(codexDir, profileConfig); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to sync profile %s runtime codex config", profileName)
	}
	museDir := filepath.Join(profileHome, ".config", "muse")
	if err := p.EnsureTargetMuseSettingsJSON(museDir, profileConfig); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to sync profile %s runtime muse config", profileName)
	}

	p.syncHooksForHome(profileHome, hooksJSONContent, hooksDir)
	return nil
}

func (p *Provisioner) syncProfileRules(profileName, profileHome string) {
	rules, err := p.compileTargetRules(TargetEphemeral)
	if err != nil {
		log.Printf("[Env] Warning: failed to compile rules for profile %s: %v", profileName, err)
		return
	}
	if err := p.syncRulesToDir(rules, filepath.Join(profileHome, ".gemini")); err != nil {
		log.Printf("[Env] Warning: failed to sync rules to profile %s runtime: %v", profileName, err)
	}
	if err := p.syncClaudeMD(rules, filepath.Join(profileHome, ".claude")); err != nil {
		log.Printf("[Env] Warning: failed to sync profile %s runtime CLAUDE.md: %v", profileName, err)
	}
	if err := p.syncCodexMD(rules, filepath.Join(profileHome, ".codex")); err != nil {
		log.Printf("[Env] Warning: failed to sync profile %s runtime AGENTS.md: %v", profileName, err)
	}
	if err := p.syncCodexMD(rules, filepath.Join(profileHome, ".config", "muse")); err != nil {
		log.Printf("[Env] Warning: failed to sync profile %s runtime muse AGENTS.md: %v", profileName, err)
	}
}

// EnsureTargetMcpConfig writes raw JSON configuration into <targetGeminiDir>/config/mcp_config.json.
func (p *Provisioner) EnsureTargetMcpConfig(targetGeminiDir string, rawConfig json.RawMessage) error {
	if p == nil || targetGeminiDir == "" {
		return nil
	}
	if len(rawConfig) == 0 {
		return nil
	}
	trimmed := strings.TrimSpace(string(rawConfig))
	if trimmed == "" || trimmed == `""` || trimmed == "null" {
		return nil
	}

	configDir := filepath.Join(targetGeminiDir, "config")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to create config directory %s", configDir)
	}
	targetPath := filepath.Join(configDir, "mcp_config.json")

	var configContent []byte
	var strVal string
	if err := json.Unmarshal(rawConfig, &strVal); err == nil && strVal != "" {
		configContent = []byte(strVal)
	} else {
		configContent = rawConfig
	}

	var js map[string]any
	var serverList []string
	if err := json.Unmarshal(configContent, &js); err == nil {
		if servers, ok := js["mcpServers"].(map[string]any); ok {
			for name := range servers {
				serverList = append(serverList, name)
			}
		}
		if formatted, err := json.MarshalIndent(js, "", "  "); err == nil {
			configContent = formatted
		}
	}

	if err := p.writeAtomic(targetPath, string(configContent)); err != nil {
		log.Printf("Failed to write %s: %v", targetPath, err)
		return oops.In(errDomain).Wrapf(err, "failed to write mcp config")
	}
	log.Printf("Configured %d MCP server(s) in %s: %v", len(serverList), targetPath, serverList)
	return nil
}
