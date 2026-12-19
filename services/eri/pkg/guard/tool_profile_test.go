package guard

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/eriwire"
)

func TestCheckToolProfile(t *testing.T) {
	t.Parallel()
	const profile = "readonly_social"
	const allowCSV = "escalate_to_discord,get_users_mentions,search_posts_all"

	profileEnv := map[string]string{
		eriwire.EnvToolProfile:        profile,
		eriwire.EnvToolProfileAllowed: allowCSV,
	}
	emptyAllowEnv := map[string]string{
		eriwire.EnvToolProfile:        profile,
		eriwire.EnvToolProfileAllowed: "  ,  ",
	}

	tests := []struct {
		name     string
		env      map[string]string
		toolName string
		args     ToolArgs
		wantDeny bool
	}{
		// Continuity: unset/empty ERI_TOOL_PROFILE allows everything.
		{name: "unset profile allows native bash", env: nil, toolName: "run_command", wantDeny: false},
		{name: "empty profile allows write MCP", env: map[string]string{eriwire.EnvToolProfile: "  "}, toolName: "mcp__x-aerial__create_posts", wantDeny: false},

		// Empty allowlist denies everything.
		{name: "empty allowlist denies native tool", env: emptyAllowEnv, toolName: "read_file", wantDeny: true},
		{name: "empty allowlist denies MCP tool", env: emptyAllowEnv, toolName: "call_mcp_tool", args: ToolArgs{ServerName: "x-aerial", ToolName: "get_users_mentions"}, wantDeny: true},
		{name: "empty tool name denied when profile active", env: profileEnv, toolName: "", wantDeny: true},

		// Native tools denied by default.
		{name: "denies run_command", env: profileEnv, toolName: "run_command", wantDeny: true},
		{name: "denies Bash", env: profileEnv, toolName: "Bash", wantDeny: true},
		{name: "denies exec_command", env: profileEnv, toolName: "exec_command", wantDeny: true},
		{name: "denies write_file", env: profileEnv, toolName: "write_file", wantDeny: true},
		{name: "denies edit_file", env: profileEnv, toolName: "edit_file", wantDeny: true},
		{name: "denies read_file", env: profileEnv, toolName: "read_file", wantDeny: true},
		{name: "denies invoke_subagent", env: profileEnv, toolName: "invoke_subagent", wantDeny: true},
		{name: "denies search_web", env: profileEnv, toolName: "search_web", wantDeny: true},
		{name: "denies run_workflow", env: profileEnv, toolName: "run_workflow", wantDeny: true},
		{name: "denies swarm", env: profileEnv, toolName: "swarm", wantDeny: true},
		{name: "denies schedule", env: profileEnv, toolName: "schedule", wantDeny: true},
		{name: "denies codex exec code mode", env: profileEnv, toolName: "exec", wantDeny: true},

		// Explicitly allowlisted native tool.
		{
			name:     "allows explicitly allowlisted native tool",
			env:      map[string]string{eriwire.EnvToolProfile: profile, eriwire.EnvToolProfileAllowed: "read_file, bash"},
			toolName: "exec_command",
			wantDeny: false,
		},

		// Antigravity call_mcp_tool.
		{name: "agy allows allowlisted read MCP tool", env: profileEnv, toolName: "call_mcp_tool", args: ToolArgs{ServerName: "x-aerial", ToolName: "get_users_mentions"}, wantDeny: false},
		{name: "agy allows escalate_to_discord", env: profileEnv, toolName: "default_api:call_mcp_tool", args: ToolArgs{ServerNameLower: "escalate", ToolNameLower: "escalate_to_discord"}, wantDeny: false},
		{name: "agy denies write MCP tool", env: profileEnv, toolName: "call_mcp_tool", args: ToolArgs{ServerName: "x-aerial", ToolName: "create_posts"}, wantDeny: true},
		{name: "agy denies empty MCP tool name", env: profileEnv, toolName: "call_mcp_tool", args: ToolArgs{ServerName: "x-aerial"}, wantDeny: true},

		// Claude / Muse mcp__<server>__<tool>.
		{name: "claude allows allowlisted MCP tool", env: profileEnv, toolName: "mcp__x-aerial__search_posts_all", wantDeny: false},
		{name: "claude allows escalate_to_discord", env: profileEnv, toolName: "mcp__escalate__escalate_to_discord", wantDeny: false},
		{name: "claude denies write MCP tool", env: profileEnv, toolName: "mcp__x-aerial__create_posts", wantDeny: true},
		{name: "claude denies malformed short mcp tool", env: profileEnv, toolName: "mcp__short", wantDeny: true},

		// Codex namespace="mcp__<server>" and muse mcp:<server>:<tool>.
		{name: "codex namespace allows allowlisted MCP tool", env: profileEnv, toolName: "get_users_mentions", args: ToolArgs{Namespace: "mcp__x-aerial"}, wantDeny: false},
		{name: "codex namespace denies write MCP tool", env: profileEnv, toolName: "create_posts", args: ToolArgs{Namespace: "mcp__x-aerial"}, wantDeny: true},
		{name: "colon mcp allows allowlisted tool", env: profileEnv, toolName: "mcp:escalate:escalate_to_discord", wantDeny: false},
		{name: "colon mcp denies non-allowlisted tool", env: profileEnv, toolName: "mcp:x-aerial:create_posts", wantDeny: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := CheckToolProfile(tc.toolName, tc.args, mapEnv(tc.env))
			require.NotNil(t, d)
			if tc.wantDeny {
				assert.Equal(t, DecisionDeny, d.Decision, "reason=%s", d.Reason)
				assert.NotEmpty(t, d.Reason)
			} else {
				assert.Equal(t, DecisionAllow, d.Decision, "reason=%s", d.Reason)
			}
		})
	}
}

func TestCheckToolProfile_NilGetenvAllows(t *testing.T) {
	t.Parallel()
	d := CheckToolProfile("run_command", ToolArgs{}, nil)
	require.NotNil(t, d)
	assert.Equal(t, DecisionAllow, d.Decision)
}

func TestProcessWithOptions_ToolProfileModes(t *testing.T) {
	t.Parallel()
	opts := Options{
		BatchDir: t.TempDir(),
		Getenv: mapEnv(map[string]string{
			eriwire.EnvToolProfile:        "readonly_social",
			eriwire.EnvToolProfileAllowed: "get_users_mentions,escalate_to_discord",
		}),
		EgressScanner: fakeEgressScanner{},
	}

	tests := []struct {
		name     string
		mode     string
		input    string
		wantDeny bool
	}{
		{
			name:     "tool-profile mode denies agy run_command",
			mode:     string(ModeToolProfile),
			input:    `{"toolCall":{"name":"run_command","args":{"CommandLine":"ls"}}}`,
			wantDeny: true,
		},
		{
			name:     "tool-profile mode allows agy allowlisted MCP tool",
			mode:     string(ModeToolProfile),
			input:    `{"toolCall":{"name":"call_mcp_tool","args":{"ServerName":"x-aerial","ToolName":"get_users_mentions"}}}`,
			wantDeny: false,
		},
		{
			name:     "all mode denies claude Bash first",
			mode:     string(ModeAll),
			input:    `{"session_id":"s1","hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"git status"}}`,
			wantDeny: true,
		},
		{
			name:     "all mode denies claude write MCP tool",
			mode:     string(ModeAll),
			input:    `{"session_id":"s1","hook_event_name":"PreToolUse","tool_name":"mcp__x-aerial__create_posts","tool_input":{"text":"hi"}}`,
			wantDeny: true,
		},
		{
			name:     "all mode allows claude escalate_to_discord",
			mode:     string(ModeAll),
			input:    `{"session_id":"s1","hook_event_name":"PreToolUse","tool_name":"mcp__escalate__escalate_to_discord","tool_input":{"summary":"alert"}}`,
			wantDeny: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := runGuard(t, opts, tc.mode, tc.input)
			if tc.wantDeny {
				assert.Equal(t, DecisionDeny, d.Decision)
			} else {
				assert.Equal(t, DecisionAllow, d.Decision)
			}
		})
	}
}
