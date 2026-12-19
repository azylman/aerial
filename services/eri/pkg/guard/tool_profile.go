package guard

import (
	"fmt"
	"strings"

	"github.com/azylman/aerial/pkg/eriwire"
)

func parseToolProfileAllowlist(raw string) map[string]bool {
	allowed := make(map[string]bool)
	for entry := range strings.SplitSeq(raw, ",") {
		if norm := normalizeToolName(entry); norm != "" {
			allowed[norm] = true
		}
	}
	return allowed
}

// CheckToolProfile enforces a default-deny tool allowlist whenever ERI_TOOL_PROFILE is set.
// When ERI_TOOL_PROFILE is empty (or getenv is nil), it allows every call so normal turns are
// untouched. When set, every MCP call and every native tool is denied unless its normalized
// tool name appears in ERI_TOOL_PROFILE_ALLOWED (empty allowlist = deny all).
func CheckToolProfile(toolName string, args ToolArgs, getenv func(string) string) *Decision {
	if getenv == nil {
		return &Decision{Decision: DecisionAllow}
	}
	profile := strings.TrimSpace(getenv(eriwire.EnvToolProfile))
	if profile == "" {
		return &Decision{Decision: DecisionAllow}
	}

	allowed := parseToolProfileAllowlist(getenv(eriwire.EnvToolProfileAllowed))
	if call, isMCP := resolveMCPCall(toolName, nil, args); isMCP {
		mcpTool := normalizeToolName(call.Tool)
		if mcpTool != "" && allowed[mcpTool] {
			return &Decision{Decision: DecisionAllow}
		}
		return &Decision{
			Decision: DecisionDeny,
			Reason:   fmt.Sprintf("tool %q denied by tool profile %q (MCP tool not in allowlist)", mcpTool, profile),
		}
	}

	norm := normalizeToolName(toolName)
	if norm != "" && allowed[norm] {
		return &Decision{Decision: DecisionAllow}
	}
	return &Decision{
		Decision: DecisionDeny,
		Reason:   fmt.Sprintf("tool %q denied by tool profile %q (native tool not in allowlist)", norm, profile),
	}
}
