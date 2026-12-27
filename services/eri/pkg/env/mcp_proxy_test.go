package env

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/config"
)

func TestLoadTargetMCPConfig_MCPProxy(t *testing.T) {
	t.Parallel()
	servers := map[string]json.RawMessage{
		"docket":  json.RawMessage(`{"serverUrl":"http://docket.aerial/mcp?team=1","headers":{"Authorization":"Bearer tok"}}`),
		"kernel":  json.RawMessage(`{"url":"http://kernel.aerial/mcp","type":"http"}`),
		"github":  json.RawMessage(`{"url":"http://github.aerial/mcp","type":"http","instructions":"Use github sparingly","enabled_tools":["issue_read","search_code"],"disabled_tools":["delete_repo"],"require_approval_tools":["create_issue"],"response_filters":{"search_code":".items[] | {name: .name, path: .path}","bad_filter":"[invalid jq"}}`),
		"discord": json.RawMessage(`{"url":"http://discord.aerial/mcp","type":"http","instructions":"Use discord carefully","enabledTools":["send_message"],"disabledTools":["kick_member"],"requireApprovalTools":["delete_message"],"responseFilters":{"send_message":"."}}`),
		"legacy":  json.RawMessage(`{"url":"http://legacy.aerial/sse","type":"sse"}`),
		"browser": json.RawMessage(`{"command":"npx","args":["browser-mcp"]}`),
	}
	verbatimAgy := `{"mcpServers":{
		"docket":{"serverUrl":"http://docket.aerial/mcp?team=1","headers":{"Authorization":"Bearer tok"}},
		"kernel":{"url":"http://kernel.aerial/mcp","type":"http"},
		"github":{"url":"http://github.aerial/mcp","type":"http"},
		"discord":{"url":"http://discord.aerial/mcp","type":"http"},
		"legacy":{"url":"http://legacy.aerial/sse","type":"sse"},
		"browser":{"command":"npx","args":["browser-mcp"]}}}`
	verbatimClaude := `{"mcpServers":{
		"docket":{"type":"http","url":"http://docket.aerial/mcp?team=1","headers":{"Authorization":"Bearer tok"}},
		"kernel":{"url":"http://kernel.aerial/mcp","type":"http"},
		"github":{"type":"http","url":"http://github.aerial/mcp"},
		"discord":{"type":"http","url":"http://discord.aerial/mcp"},
		"legacy":{"url":"http://legacy.aerial/sse","type":"sse"},
		"browser":{"command":"npx","args":["browser-mcp"]}}}`
	tests := []struct {
		name          string
		proxyPort     string
		wantAgy       string
		wantClaude    string
		wantUpstreams map[string]string
	}{
		{name: "tracing disabled writes configs verbatim and strips policy fields", wantAgy: verbatimAgy, wantClaude: verbatimClaude},
		{
			name:      "tracing enabled routes http servers through the proxy",
			proxyPort: "8080",
			wantAgy: `{"mcpServers":{
				"docket":{"serverUrl":"http://127.0.0.1:8080/internal/mcp-proxy/voice/docket","headers":{"Authorization":"Bearer tok"}},
				"kernel":{"url":"http://127.0.0.1:8080/internal/mcp-proxy/voice/kernel","type":"http"},
				"github":{"url":"http://127.0.0.1:8080/internal/mcp-proxy/voice/github","type":"http"},
				"discord":{"url":"http://127.0.0.1:8080/internal/mcp-proxy/voice/discord","type":"http"},
				"legacy":{"url":"http://legacy.aerial/sse","type":"sse"},
				"browser":{"command":"npx","args":["browser-mcp"]}}}`,
			wantClaude: `{"mcpServers":{
				"docket":{"type":"http","url":"http://127.0.0.1:8080/internal/mcp-proxy/voice/docket","headers":{"Authorization":"Bearer tok","X-Eri-Daemon":"${ERI_DAEMON_ID:-}"}},
				"kernel":{"url":"http://127.0.0.1:8080/internal/mcp-proxy/voice/kernel","type":"http","headers":{"X-Eri-Daemon":"${ERI_DAEMON_ID:-}"}},
				"github":{"type":"http","url":"http://127.0.0.1:8080/internal/mcp-proxy/voice/github","headers":{"X-Eri-Daemon":"${ERI_DAEMON_ID:-}"}},
				"discord":{"type":"http","url":"http://127.0.0.1:8080/internal/mcp-proxy/voice/discord","headers":{"X-Eri-Daemon":"${ERI_DAEMON_ID:-}"}},
				"legacy":{"url":"http://legacy.aerial/sse","type":"sse"},
				"browser":{"command":"npx","args":["browser-mcp"]}}}`,
			wantUpstreams: map[string]string{
				"docket":  "http://docket.aerial/mcp?team=1",
				"kernel":  "http://kernel.aerial/mcp",
				"github":  "http://github.aerial/mcp",
				"discord": "http://discord.aerial/mcp",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := newTestConfig(func(c *config.ConfigData) { c.McpServers.Voice = servers })
			var routes *MCPProxyRoutes
			if tc.proxyPort != "" {
				routes = NewMCPProxyRoutes(tc.proxyPort)
			}
			p := newDisabledProvisioner(t, t.TempDir(), "").WithMCPProxy(routes)
			raw := p.LoadTargetMCPConfig(cfg, TargetVoice)
			assertJSONEqual(t, "agy config", raw, tc.wantAgy)

			claudeDir := t.TempDir()
			require.NoError(t, p.EnsureTargetClaudeMcpConfig(claudeDir, raw), "EnsureTargetClaudeMcpConfig")
			claude, err := os.ReadFile(filepath.Join(claudeDir, "mcp_config.json"))
			require.NoError(t, err, "read claude config")
			assertJSONEqual(t, "claude config", claude, tc.wantClaude)

			for _, name := range []string{"docket", "kernel", "github", "discord", "legacy", "browser"} {
				got, ok := routes.Upstream(string(TargetVoice), name)
				want, wantOK := tc.wantUpstreams[name]
				assert.Equal(t, want, got, "Upstream(voice, %s)", name)
				assert.Equal(t, wantOK, ok, "Upstream(voice, %s) ok", name)
			}

			if tc.proxyPort != "" {
				assertPolicyExpectations(t, routes)
			}
		})
	}
}

func TestLoadTargetMCPConfig_DiscordChecklist(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		target        RuleTarget
		proxyPort     string
		discordConfig map[string]json.RawMessage
		wantChecklist string
		wantUpstream  string
	}{
		{
			name:          "discord target with proxy injects checklist server",
			target:        TargetDiscord,
			proxyPort:     "4028",
			wantChecklist: `{"type":"http","url":"http://127.0.0.1:4028/internal/mcp-proxy/discord/checklist"}`,
			wantUpstream:  "http://127.0.0.1:4028/internal/checklist/mcp",
		},
		{
			name:      "explicit checklist override is preserved",
			target:    TargetDiscord,
			proxyPort: "4028",
			discordConfig: map[string]json.RawMessage{
				"checklist": json.RawMessage(`{"type":"http","url":"http://custom.aerial/checklist"}`),
			},
			wantChecklist: `{"type":"http","url":"http://127.0.0.1:4028/internal/mcp-proxy/discord/checklist"}`,
			wantUpstream:  "http://custom.aerial/checklist",
		},
		{
			name:   "discord target without proxy does not inject checklist",
			target: TargetDiscord,
		},
		{
			name:      "discord target with empty proxy port does not inject checklist",
			target:    TargetDiscord,
			proxyPort: " ",
		},
		{
			name:      "ephemeral target with proxy does not inject checklist",
			target:    TargetEphemeral,
			proxyPort: "4028",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := newTestConfig(func(c *config.ConfigData) {
				c.McpServers.Discord = tc.discordConfig
			})
			var routes *MCPProxyRoutes
			if tc.proxyPort != "" {
				routes = NewMCPProxyRoutes(tc.proxyPort)
			}
			p := newDisabledProvisioner(t, t.TempDir(), "").WithMCPProxy(routes)
			raw := p.LoadTargetMCPConfig(cfg, tc.target)

			var parsed struct {
				MCPServers map[string]json.RawMessage `json:"mcpServers"`
			}
			require.NoError(t, json.Unmarshal(raw, &parsed), "unmarshal config")
			gotChecklist, exists := parsed.MCPServers["checklist"]
			if tc.wantChecklist == "" {
				assert.False(t, exists, "unexpected checklist server: %s", gotChecklist)
				return
			}
			require.True(t, exists, "missing checklist server in %s", raw)
			assertJSONEqual(t, "checklist server", gotChecklist, tc.wantChecklist)
			gotUp, ok := routes.Upstream(string(tc.target), "checklist")
			assert.True(t, ok, "Upstream(%q, checklist) ok", tc.target)
			assert.Equal(t, tc.wantUpstream, gotUp, "Upstream(%q, checklist)", tc.target)
		})
	}
}

func assertPolicyExpectations(t *testing.T, routes *MCPProxyRoutes) {
	t.Helper()
	var nilRoutes *MCPProxyRoutes
	_, ok := nilRoutes.Policy(string(TargetVoice), "github")
	assert.False(t, ok, "nil routes Policy should return false")
	_, ok = routes.Policy("unknown_target", "github")
	assert.False(t, ok, "unknown target Policy should return false")

	ghPolicy, ok := routes.Policy(string(TargetVoice), "github")
	require.True(t, ok, "Policy(voice, github) not found")
	assert.Equal(t, "Use github sparingly", ghPolicy.Instructions, "github instructions")
	assert.True(t, ghPolicy.EnabledTools["issue_read"] && ghPolicy.EnabledTools["search_code"], "github enabled tools = %+v, want issue_read and search_code", ghPolicy.EnabledTools)
	assert.True(t, ghPolicy.DisabledTools["delete_repo"], "github disabled tools = %+v, want delete_repo", ghPolicy.DisabledTools)
	assert.True(t, ghPolicy.RequiresApproval("create_issue"), "github approval required tools = %+v, want create_issue", ghPolicy.ApprovalRequiredTools)
	assert.True(t, ghPolicy.DisabledTools["bad_filter"], "github disabled tools = %+v, want bad_filter disabled due to invalid filter", ghPolicy.DisabledTools)
	assert.NotNil(t, ghPolicy.ResponseFilters["search_code"], "github search_code filter missing")
	assert.Nil(t, ghPolicy.ResponseFilters["bad_filter"], "github bad_filter unexpectedly compiled")

	dcPolicy, ok := routes.Policy(string(TargetVoice), "discord")
	require.True(t, ok, "Policy(voice, discord) not found")
	assert.Equal(t, "Use discord carefully", dcPolicy.Instructions, "discord instructions")
	assert.True(t, dcPolicy.EnabledTools["send_message"], "discord enabled tools = %+v, want send_message", dcPolicy.EnabledTools)
	assert.True(t, dcPolicy.DisabledTools["kick_member"], "discord disabled tools = %+v, want kick_member", dcPolicy.DisabledTools)
	assert.True(t, dcPolicy.RequiresApproval("DELETE_MESSAGE"), "discord approval required tools = %+v, want delete_message", dcPolicy.ApprovalRequiredTools)
	assert.NotNil(t, dcPolicy.ResponseFilters["send_message"], "discord send_message filter missing")

	rawMap := map[string]any{
		"slice_server": map[string]any{
			"url":                    "http://slice.aerial/mcp",
			"enabled_tools":          []string{"slice_tool", " "},
			"disabled_tools":         []string{"bad_slice"},
			"require_approval_tools": []string{"slice_tool"},
			"response_filters":       map[string]string{"slice_tool": "."},
		},
		"invalid_entry": "not_map",
		"empty_url":     map[string]any{"name": "no_url"},
	}
	routes.rewrite(TargetVoice, rawMap)
	StripProxyPolicyFields(rawMap)
	sliceEntry, ok := rawMap["slice_server"].(map[string]any)
	require.True(t, ok)
	assert.NotContains(t, sliceEntry, "require_approval_tools")
	slicePolicy, ok := routes.Policy(string(TargetVoice), "slice_server")
	assert.True(t, ok && slicePolicy.EnabledTools["slice_tool"] && slicePolicy.DisabledTools["bad_slice"] && slicePolicy.RequiresApproval("slice_tool") && slicePolicy.ResponseFilters["slice_tool"] != nil, "slice_server policy not extracted properly: %+v", slicePolicy)
}

func TestExtractResponseFilters_AfterConfigLoad(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		filter       string
		wantCompiled bool
	}{
		{name: "jq variables survive config load and compile", filter: `(.items // []) as $m | ([($args.offset // 0), 0] | max) as $o | {total: ($m | length), offset: $o}`, wantCompiled: true},
		{name: "invalid filter blocks the tool", filter: `[invalid jq`, wantCompiled: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			filterJSON, err := json.Marshal(tc.filter)
			require.NoError(t, err, "marshal filter")
			yamlPath := filepath.Join(t.TempDir(), "config.yaml")
			content := "channels:\n  default:\n    mode: \"threads\"\nmcp_servers:\n  discord:\n    search:\n      url: \"http://search.aerial/mcp\"\n      responseFilters:\n        search_messages: " + string(filterJSON) + "\n"
			require.NoError(t, os.WriteFile(yamlPath, []byte(content), 0o600), "write config")
			cfg, err := config.LoadConfigFromLookup(func(string) string { return "leaked" }, yamlPath)
			require.NoError(t, err, "LoadConfigFromLookup")

			var entry map[string]any
			require.NoError(t, json.Unmarshal(cfg.Current().McpServers.Discord["search"], &entry), "unmarshal server entry")
			disabled := make(map[string]bool)
			filters := extractResponseFilters(entry, disabled)
			assert.Equal(t, tc.wantCompiled, filters["search_messages"] != nil, "search_messages compiled")
			assert.Equal(t, !tc.wantCompiled, disabled["search_messages"], "search_messages disabled")
		})
	}
}

func TestEnsureTargetCodexConfigTOML_MCPProxy(t *testing.T) {
	t.Parallel()
	servers := map[string]json.RawMessage{
		"docket":  json.RawMessage(`{"serverUrl":"http://docket.aerial/mcp?team=1","headers":{"Authorization":"Bearer tok"}}`),
		"kernel":  json.RawMessage(`{"url":"http://kernel.aerial/mcp","type":"http"}`),
		"browser": json.RawMessage(`{"command":"npx","args":["browser-mcp"]}`),
	}
	tests := []struct {
		name          string
		proxyPort     string
		wantCodexSubs []string
	}{
		{
			name: "tracing disabled writes verbatim url and headers",
			wantCodexSubs: []string{
				"[features]\nhooks = true",
				`url = "http://docket.aerial/mcp?team=1"`,
				`http_headers = { "Authorization" = "Bearer tok" }`,
				`url = "http://kernel.aerial/mcp"`,
				`command = "npx"`,
				`args = ["browser-mcp"]`,
			},
		},
		{
			name:      "tracing enabled routes url through proxy with env_http_headers",
			proxyPort: "8080",
			wantCodexSubs: []string{
				"[otel]",
				`log_user_prompt = false`,
				`log_agent_responses = false`,
				`log_sse_deltas = false`,
				`log_guardian_assessments = false`,
				`tool_result = { max_bytes = 0 }`,
				`endpoint = "http://127.0.0.1:8080/internal/otel/v1/logs/voice"`,
				`url = "http://127.0.0.1:8080/internal/mcp-proxy/voice/docket"`,
				`env_http_headers = { "X-Eri-Daemon" = "ERI_DAEMON_ID" }`,
				`url = "http://127.0.0.1:8080/internal/mcp-proxy/voice/kernel"`,
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := newTestConfig(func(c *config.ConfigData) { c.McpServers.Voice = servers })
			var routes *MCPProxyRoutes
			if tc.proxyPort != "" {
				routes = NewMCPProxyRoutes(tc.proxyPort)
			}
			p := newDisabledProvisioner(t, t.TempDir(), "").WithMCPProxy(routes)
			raw := p.LoadTargetMCPConfig(cfg, TargetVoice)

			codexDir := t.TempDir()
			require.NoError(t, p.EnsureTargetCodexConfigTOML(codexDir, raw), "EnsureTargetCodexConfigTOML")
			codexBytes, err := os.ReadFile(filepath.Join(codexDir, "config.toml"))
			require.NoError(t, err, "read codex config")
			codexStr := string(codexBytes)
			for _, sub := range tc.wantCodexSubs {
				assert.Contains(t, codexStr, sub, "codex config missing substring")
			}

			museDir := t.TempDir()
			require.NoError(t, p.EnsureTargetMuseSettingsJSON(museDir, raw), "EnsureTargetMuseSettingsJSON")
			museBytes, mErr := os.ReadFile(filepath.Join(museDir, "settings.json"))
			require.NoError(t, mErr, "read muse config")
			museStr := string(museBytes)
			if tc.proxyPort != "" {
				assert.Contains(t, museStr, `"${ERI_DAEMON_ID:-}"`, "muse config missing X-Eri-Daemon header")
			}
		})
	}
}

func TestFormatCodexConfigTOML(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		raw       json.RawMessage
		proxyBase string
		contains  []string
		excludes  []string
	}{
		{
			name:     "empty or null raw config",
			raw:      json.RawMessage(`null`),
			contains: []string{"[features]\nhooks = true\n"},
		},
		{
			name:     "nil raw config",
			raw:      nil,
			contains: []string{"[features]\nhooks = true\n"},
		},
		{
			name:     "quoted empty string",
			raw:      json.RawMessage(`""`),
			contains: []string{"[features]\nhooks = true\n"},
		},
		{
			name:     "string encoded json",
			raw:      json.RawMessage(`"{\"mcpServers\":{\"srv\":{\"url\":\"http://test\"}}}"`),
			contains: []string{"[mcp_servers.srv]", `url = "http://test"`},
		},
		{
			name:     "invalid json returns default features",
			raw:      json.RawMessage(`{not-json`),
			contains: []string{"[features]\nhooks = true\n"},
		},
		{
			name: "server with http_headers and headers",
			raw: json.RawMessage(`{"mcpServers":{
				"h1":{"url":"http://h1","http_headers":{"H1":"V1"}},
				"h2":{"url":"http://h2","headers":{"H2":"V2"}}
			}}`),
			contains: []string{
				`[mcp_servers.h1]`,
				`http_headers = { "H1" = "V1" }`,
				`[mcp_servers.h2]`,
				`http_headers = { "H2" = "V2" }`,
			},
		},
		{
			name:      "proxyBase matching url sets env_http_headers and otel block",
			raw:       json.RawMessage(`{"mcpServers":{"proxied":{"url":"http://127.0.0.1:8080/mcp"}}}`),
			proxyBase: "http://127.0.0.1:8080",
			contains: []string{
				`[otel]`,
				`log_user_prompt = false`,
				`log_agent_responses = false`,
				`tool_result = { max_bytes = 0 }`,
				`endpoint = "http://127.0.0.1:8080/internal/otel/v1/logs"`,
				`[mcp_servers.proxied]`,
				`env_http_headers = { "X-Eri-Daemon" = "ERI_DAEMON_ID" }`,
			},
		},
		{
			name:      "proxyBase with target suffix in path",
			raw:       json.RawMessage(`null`),
			proxyBase: "http://127.0.0.1:8080/internal/mcp-proxy/voice",
			contains: []string{
				`[otel]`,
				`endpoint = "http://127.0.0.1:8080/internal/otel/v1/logs/voice"`,
			},
		},
		{
			name: "command with args and env",
			raw:  json.RawMessage(`{"mcpServers":{"local":{"command":"cli","args":["--flag","val"],"env":{"KEY":"VAL"}}}}`),
			contains: []string{
				`[mcp_servers.local]`,
				`command = "cli"`,
				`args = ["--flag", "val"]`,
				`[mcp_servers.local.env]`,
				`KEY = "VAL"`,
			},
		},
		{
			name: "server name and env key with dots and spaces quoted",
			raw:  json.RawMessage(`{"mcpServers":{"my.server":{"command":"cli","env":{"MY.ENV KEY":"VAL"}}}}`),
			contains: []string{
				`[mcp_servers."my.server"]`,
				`[mcp_servers."my.server".env]`,
				`"MY.ENV KEY" = "VAL"`,
			},
		},
		{
			name: "empty server name key quoted",
			raw:  json.RawMessage(`{"mcpServers":{"":{"command":"cli"}}}`),
			contains: []string{
				`[mcp_servers.""]`,
			},
		},
		{
			name: "command without command field and non-map entry",
			raw: json.RawMessage(`{"mcpServers":{
				"nocmd":{"args":["arg1"]},
				"invalid_entry":"not-a-map"
			}}`),
			contains: []string{
				`[mcp_servers.nocmd]`,
				`command = ""`,
				`args = ["arg1"]`,
			},
			excludes: []string{
				`[mcp_servers.invalid_entry]`,
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out := FormatCodexConfigTOML(tc.raw, tc.proxyBase)
			for _, want := range tc.contains {
				assert.Contains(t, out, want, "FormatCodexConfigTOML() missing")
			}
			for _, dontWant := range tc.excludes {
				assert.NotContains(t, out, dontWant, "FormatCodexConfigTOML() unexpectedly contained")
			}
		})
	}
}

func TestFormatMuseSettingsJSON(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		raw       json.RawMessage
		proxyBase string
		contains  []string
		excludes  []string
	}{
		{
			name:     "empty or null raw config",
			raw:      json.RawMessage(`null`),
			contains: []string{`"schema_version": 1`, `"mcpServers": {}`, `"/usr/local/bin/hook-guard pre-invocation"`},
		},
		{
			name:     "nil raw config",
			raw:      nil,
			contains: []string{`"schema_version": 1`, `"mcpServers": {}`, `"/usr/local/bin/hook-guard all"`},
		},
		{
			name:     "string encoded json",
			raw:      json.RawMessage(`"{\"mcpServers\":{\"srv\":{\"url\":\"http://test\"}}}"`),
			contains: []string{`"type": "streamable-http"`, `"url": "http://test"`},
		},
		{
			name: "server with http_headers and headers",
			raw: json.RawMessage(`{"mcpServers":{
				"h1":{"url":"http://h1","http_headers":{"H1":"V1"}},
				"h2":{"url":"http://h2","headers":{"H2":"V2"}}
			}}`),
			contains: []string{
				`"h1"`,
				`"type": "streamable-http"`,
				`"url": "http://h1"`,
				`"H1": "V1"`,
				`"h2"`,
				`"url": "http://h2"`,
				`"H2": "V2"`,
			},
		},
		{
			name:      "proxyBase matching url sets X-Eri-Daemon",
			raw:       json.RawMessage(`{"mcpServers":{"proxied":{"url":"http://127.0.0.1:8080/mcp"}}}`),
			proxyBase: "http://127.0.0.1:8080",
			contains: []string{
				`"proxied"`,
				`"type": "streamable-http"`,
				`"X-Eri-Daemon": "${ERI_DAEMON_ID:-}"`,
			},
		},
		{
			name: "command with args and env",
			raw:  json.RawMessage(`{"mcpServers":{"local":{"command":"cli","args":["--flag","val"],"env":{"KEY":"VAL"}}}}`),
			contains: []string{
				`"local"`,
				`"type": "stdio"`,
				`"command": "cli"`,
				`"--flag"`,
				`"val"`,
				`"KEY": "VAL"`,
			},
		},
		{
			name: "hooks canonical structure verified",
			raw:  json.RawMessage(`null`),
			contains: []string{
				`"UserPromptSubmit"`,
				`"/usr/local/bin/hook-guard pre-invocation"`,
				`"PreToolUse"`,
				`".*"`,
				`"/usr/local/bin/hook-guard all"`,
				`"PostToolUse"`,
				`"edit_file|write_file|Edit|MultiEdit|Write"`,
				`"/usr/local/bin/hook-guard post-batch"`,
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out := FormatMuseSettingsJSON(tc.raw, tc.proxyBase)
			for _, want := range tc.contains {
				assert.Contains(t, out, want, "FormatMuseSettingsJSON() missing")
			}
			for _, dontWant := range tc.excludes {
				assert.NotContains(t, out, dontWant, "FormatMuseSettingsJSON() unexpectedly contained")
			}
		})
	}
}

func assertJSONEqual(t *testing.T, what string, got []byte, want string) {
	t.Helper()
	var g, w any
	require.NoError(t, json.Unmarshal(got, &g), "%s: invalid JSON %s", what, got)
	require.NoError(t, json.Unmarshal([]byte(want), &w), "%s: invalid expectation", what)
	assert.Equal(t, w, g, "%s = %s, want %s", what, got, want)
}

func TestResolveDiscordMCPServers(t *testing.T) {
	t.Parallel()

	cfg := config.NewFromData(&config.ConfigData{
		McpServers: config.TargetMcpConfig{
			Common: map[string]json.RawMessage{
				"ha":        json.RawMessage(`{"serverUrl":"http://ha-mcp.aerial/mcp","headers":{"X-Test":"1"},"enabledTools":["turn_on","turn_off"],"disabledTools":["turn_off"],"requireApprovalTools":["turn_on"]}`),
				"stdio_srv": json.RawMessage(`{"command":"/usr/bin/foo","args":["--bar"]}`),
				"sse_srv":   json.RawMessage(`{"type":"sse","url":"http://sse.aerial/events"}`),
				"approvals": json.RawMessage(`{"url":"http://127.0.0.1:8080/internal/approvals/mcp"}`),
				"checklist": json.RawMessage(`{"url":"http://127.0.0.1:4028/internal/checklist/mcp"}`),
				"no_url":    json.RawMessage(`{"type":"http"}`),
			},
			Discord: map[string]json.RawMessage{
				"docket": json.RawMessage(`{"url":"http://docket-mcp.aerial/mcp"}`),
			},
		},
	})

	servers := ResolveDiscordMCPServers(cfg)
	assert.Contains(t, servers, "ha")
	assert.Contains(t, servers, "docket")
	assert.NotContains(t, servers, "stdio_srv")
	assert.NotContains(t, servers, "sse_srv")
	assert.NotContains(t, servers, "approvals")
	assert.NotContains(t, servers, "checklist")
	assert.NotContains(t, servers, "no_url")

	ha := servers["ha"]
	assert.Equal(t, "http://ha-mcp.aerial/mcp", ha.ServerURL)
	assert.Equal(t, "1", ha.Headers["X-Test"])
	assert.True(t, ha.Policy.AllowsTool("turn_on"))
	assert.False(t, ha.Policy.AllowsTool("turn_off"))
	assert.False(t, ha.Policy.AllowsTool("other_tool"))
	assert.False(t, ha.Policy.AllowsTool(""))
	assert.True(t, ha.Policy.RequiresApproval("turn_on"))
	assert.True(t, ha.Policy.RequiresApproval(" TURN_ON "))
	assert.False(t, ha.Policy.RequiresApproval("turn_off"))
	assert.False(t, ha.Policy.RequiresApproval(""))

	updates, ok := servers["updates"]
	require.True(t, ok, "default core updates server should be present")
	assert.Equal(t, "http://setup-wizard.default.svc.cluster.local:8090/mcp", updates.ServerURL)
	assert.True(t, updates.Policy.AllowsTool("updates_get_status"))
	assert.True(t, updates.Policy.RequiresApproval("updates_request_update"))
	assert.True(t, updates.Policy.RequiresApproval("updates_cancel_request"))
	assert.False(t, updates.Policy.RequiresApproval("updates_get_status"))
}

func TestCoreMCPRegistry_DefaultsOverridesAndTombstones(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name               string
		target             RuleTarget
		common             map[string]json.RawMessage
		discord            map[string]json.RawMessage
		wantUpdates        bool
		wantUpstream       string
		wantReqApprove     bool
		wantCancelApprove  bool
		wantDisabledStrips bool
	}{
		{
			name:              "discord receives default updates server with approval policy",
			target:            TargetDiscord,
			wantUpdates:       true,
			wantUpstream:      "http://setup-wizard.default.svc.cluster.local:8090/mcp",
			wantReqApprove:    true,
			wantCancelApprove: true,
		},
		{
			name:   "explicit config override wins over default",
			target: TargetDiscord,
			common: map[string]json.RawMessage{
				"updates": json.RawMessage(`{"serverUrl":"http://custom-wizard.aerial:8090/mcp","requireApprovalTools":["updates_request_update"],"disabled":false}`),
			},
			wantUpdates:        true,
			wantUpstream:       "http://custom-wizard.aerial:8090/mcp",
			wantReqApprove:     true,
			wantCancelApprove:  false,
			wantDisabledStrips: true,
		},
		{
			name:   "disabled tombstone opts out of default core server",
			target: TargetDiscord,
			common: map[string]json.RawMessage{
				"updates": json.RawMessage(`{"disabled":true}`),
			},
			wantUpdates: false,
		},
		{
			name:   "case-insensitive disabled tombstone opts out of default core server",
			target: TargetDiscord,
			discord: map[string]json.RawMessage{
				"Updates": json.RawMessage(`{"disabled":true}`),
			},
			wantUpdates: false,
		},
		{
			name:        "voice target does not receive discord-only core updates server",
			target:      TargetVoice,
			wantUpdates: false,
		},
		{
			name:        "ephemeral target does not receive discord-only core updates server",
			target:      TargetEphemeral,
			wantUpdates: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := config.NewFromData(&config.ConfigData{
				McpServers: config.TargetMcpConfig{
					Common:  tc.common,
					Discord: tc.discord,
				},
			})
			routes := NewMCPProxyRoutes("4028")
			p := newDisabledProvisioner(t, t.TempDir(), "").WithMCPProxy(routes)
			raw := p.LoadTargetMCPConfig(cfg, tc.target)

			var parsed struct {
				MCPServers map[string]map[string]any `json:"mcpServers"`
			}
			require.NoError(t, json.Unmarshal(raw, &parsed))

			entry, exists := parsed.MCPServers["updates"]
			if !tc.wantUpdates {
				assert.False(t, exists, "unexpected updates server in %s", raw)
				assert.NotContains(t, parsed.MCPServers, "Updates")
				if tc.target == TargetDiscord {
					assert.NotContains(t, ResolveDiscordMCPServers(cfg), "updates")
					assert.NotContains(t, ResolveDiscordMCPServers(cfg), "Updates")
				}
				return
			}

			require.True(t, exists, "missing updates server in %s", raw)
			if tc.wantDisabledStrips {
				assert.NotContains(t, entry, "disabled")
			}
			assert.NotContains(t, entry, "requireApprovalTools")

			upstream, ok := routes.Upstream(string(tc.target), "updates")
			require.True(t, ok)
			assert.Equal(t, tc.wantUpstream, upstream)

			pol, ok := routes.Policy(string(tc.target), "updates")
			require.True(t, ok)
			assert.Equal(t, tc.wantReqApprove, pol.RequiresApproval("updates_request_update"))
			assert.Equal(t, tc.wantCancelApprove, pol.RequiresApproval("updates_cancel_request"))
			assert.False(t, pol.RequiresApproval("updates_get_status"))

			resolved := ResolveDiscordMCPServers(cfg)
			resSrv, ok := resolved["updates"]
			require.True(t, ok)
			assert.Equal(t, tc.wantUpstream, resSrv.ServerURL)
			assert.Equal(t, tc.wantReqApprove, resSrv.Policy.RequiresApproval("updates_request_update"))
			assert.Equal(t, tc.wantCancelApprove, resSrv.Policy.RequiresApproval("updates_cancel_request"))
		})
	}
}

func TestDefaultDenyDiscordSend(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		serverName      string
		entryJSON       string
		wantAllowSend   bool
		wantAllowSearch bool
		wantDisabled    bool
	}{
		{
			name:            "discord server without enabledTools denies discord_send and allows search",
			serverName:      "discord",
			entryJSON:       `{"url":"http://chat.example.internal/mcp","type":"http"}`,
			wantAllowSend:   false,
			wantAllowSearch: true,
			wantDisabled:    true,
		},
		{
			name:            "custom server name with discord-mcp host without enabledTools denies discord_send",
			serverName:      "community",
			entryJSON:       `{"url":"http://discord-mcp.aerial/mcp","type":"http"}`,
			wantAllowSend:   false,
			wantAllowSearch: true,
			wantDisabled:    true,
		},
		{
			name:            "custom server name with bare discord-mcp host and port denies discord_send",
			serverName:      "community",
			entryJSON:       `{"url":"http://discord-mcp:4001/mcp","type":"http"}`,
			wantAllowSend:   false,
			wantAllowSearch: true,
			wantDisabled:    true,
		},
		{
			name:            "discord server with explicit discord_send in enabledTools allows discord_send",
			serverName:      "discord",
			entryJSON:       `{"url":"http://discord-mcp.aerial/mcp","type":"http","enabledTools":["discord_send","discord_search_messages"]}`,
			wantAllowSend:   true,
			wantAllowSearch: true,
			wantDisabled:    false,
		},
		{
			name:            "discord server explicitly disabling discord_send even when enabled stays denied",
			serverName:      "discord",
			entryJSON:       `{"url":"http://discord-mcp.aerial/mcp","type":"http","enabledTools":["discord_send"],"disabledTools":["discord_send"]}`,
			wantAllowSend:   false,
			wantAllowSearch: false,
			wantDisabled:    true,
		},
		{
			name:            "non-discord server is unaffected",
			serverName:      "docket",
			entryJSON:       `{"url":"http://docket-mcp.aerial/mcp","type":"http"}`,
			wantAllowSend:   true,
			wantAllowSearch: true,
			wantDisabled:    false,
		},
		{
			name:            "non-discord server with discord-mcp prefix in hostname is unaffected",
			serverName:      "other",
			entryJSON:       `{"url":"http://discord-mcp-proxy.example.com/mcp","type":"http"}`,
			wantAllowSend:   true,
			wantAllowSearch: true,
			wantDisabled:    false,
		},
		{
			name:            "non-discord server with invalid url is unaffected",
			serverName:      "broken",
			entryJSON:       `{"url":"://bad-url","type":"http"}`,
			wantAllowSend:   true,
			wantAllowSearch: true,
			wantDisabled:    false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var entry map[string]any
			require.NoError(t, json.Unmarshal([]byte(tc.entryJSON), &entry))

			routes := NewMCPProxyRoutes("8080")
			routes.rewrite(TargetDiscord, map[string]any{tc.serverName: entry})
			proxyPolicy, ok := routes.Policy(string(TargetDiscord), tc.serverName)
			require.True(t, ok, "proxy policy missing for %q", tc.serverName)
			assert.Equal(t, tc.wantAllowSend, proxyPolicy.AllowsTool("discord_send"), "proxy AllowsTool(discord_send)")
			assert.Equal(t, tc.wantAllowSearch, proxyPolicy.AllowsTool("discord_search_messages"), "proxy AllowsTool(discord_search_messages)")
			assert.Equal(t, tc.wantDisabled, proxyPolicy.DisabledTools["discord_send"], "proxy DisabledTools[discord_send]")

			cfg := config.NewFromData(&config.ConfigData{
				McpServers: config.TargetMcpConfig{
					Discord: map[string]json.RawMessage{
						tc.serverName: json.RawMessage(tc.entryJSON),
					},
				},
			})
			resolved := ResolveDiscordMCPServers(cfg)
			srv, ok := resolved[tc.serverName]
			require.True(t, ok, "resolved server missing for %q", tc.serverName)
			assert.Equal(t, tc.wantAllowSend, srv.Policy.AllowsTool("discord_send"), "resolved AllowsTool(discord_send)")
			assert.Equal(t, tc.wantAllowSearch, srv.Policy.AllowsTool("discord_search_messages"), "resolved AllowsTool(discord_search_messages)")
			assert.Equal(t, tc.wantDisabled, srv.Policy.DisabledTools["discord_send"], "resolved DisabledTools[discord_send]")
		})
	}
}

func TestApplyDefaultServerToolPolicy_NilPolicy(t *testing.T) {
	t.Parallel()
	assert.NotPanics(t, func() {
		applyDefaultServerToolPolicy("discord", nil)
	})
}

func TestMCPProxyRoutes_FenceExternalContentPolicy(t *testing.T) {
	t.Parallel()
	routes := NewMCPProxyRoutes("4000")
	servers := map[string]any{
		"camel": map[string]any{"serverUrl": "http://a.aerial/mcp", "fenceExternalContent": true},
		"snake": map[string]any{"serverUrl": "http://b.aerial/mcp", "fence_external_content": true},
		"off":   map[string]any{"serverUrl": "http://c.aerial/mcp", "fenceExternalContent": "true"},
		"none":  map[string]any{"serverUrl": "http://d.aerial/mcp"},
	}
	routes.rewrite(TargetVoice, servers)
	for name, want := range map[string]bool{"camel": true, "snake": true, "off": false, "none": false} {
		pol, ok := routes.Policy(string(TargetVoice), name)
		require.True(t, ok, name)
		assert.Equal(t, want, pol.FenceExternalContent, name)
	}

	entry := map[string]any{"fenceExternalContent": true, "fence_external_content": true, "url": "x"}
	StripProxyPolicyFields(map[string]any{"s": entry})
	assert.NotContains(t, entry, "fenceExternalContent")
	assert.NotContains(t, entry, "fence_external_content")
}
