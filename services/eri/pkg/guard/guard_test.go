package guard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mapEnv returns a getenv backed by m so tests never read the real process environment.
func mapEnv(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// testOptions returns hermetic guard Options: a fresh temp batch dir, an empty environment and no
// SQL describer, so no test touches the live /tmp/aerial-batch-guard directory or Postgres. The
// allow-all fake egress scanner keeps MCP calls in every mode from failing closed.
func testOptions(t *testing.T) Options {
	t.Helper()
	return Options{BatchDir: t.TempDir(), Getenv: mapEnv(nil), EgressScanner: fakeEgressScanner{}}
}

func runGuard(t *testing.T, opts Options, mode string, input string) Decision {
	t.Helper()
	var out bytes.Buffer
	err := ProcessWithOptions(strings.NewReader(input), &out, mode, opts)
	require.NoError(t, err, "unexpected Process error")

	// Try unmarshaling as ClaudeHookResponse first if input is Claude format
	var claudeResp ClaudeHookResponse
	if err := json.Unmarshal(out.Bytes(), &claudeResp); err == nil && claudeResp.HookSpecificOutput.HookEventName != "" {
		d := Decision{
			Decision: DecisionType(claudeResp.HookSpecificOutput.PermissionDecision),
			Reason:   claudeResp.HookSpecificOutput.PermissionDecisionReason,
		}
		if len(claudeResp.HookSpecificOutput.UpdatedInput) > 0 {
			d.Overwrite = make(map[string]any, len(claudeResp.HookSpecificOutput.UpdatedInput))
			for k, v := range claudeResp.HookSpecificOutput.UpdatedInput {
				switch k {
				case "command":
					d.Overwrite["CommandLine"] = v
				case "offset":
					d.Overwrite["StartLine"] = v
				default:
					d.Overwrite[k] = v
				}
			}
		}
		return d
	}

	var d Decision
	require.NoError(t, json.Unmarshal(out.Bytes(), &d), "failed to unmarshal output %q", out.String())
	return d
}

func TestGuardProcess_EndToEnd(t *testing.T) {
	// Not t.Parallel(): subtests share one batch dir sequentially.
	opts := testOptions(t)

	tests := []struct {
		name             string
		mode             string
		input            string
		wantDeny         bool
		wantWaitMs       int
		wantOverwriteCmd string
		wantFilePath     string
	}{
		{"direct write to share aerial", "share", `{"toolCall": {"name": "write_to_file", "args": {"TargetFile": "/share/aerial/main.go"}}}`, true, 0, "", ""},
		{"edit_file in share aerial", "share", `{"toolCall": {"name": "edit_file", "args": {"path": "/share/aerial/main.go"}}}`, true, 0, "", ""},
		{"write_file in share aerial-config", "share", `{"toolCall": {"name": "write_file", "args": {"path": "/share/aerial-config/config.yaml"}}}`, true, 0, "", ""},
		{"replace content in share aerial-config", "share", `{"toolCall": {"name": "default_api:replace_file_content", "args": {"TargetFile": "/share/aerial-config/config.yaml"}}}`, true, 0, "", ""},
		{"relative traversal to share aerial", "share", `{"toolCall": {"name": "write_to_file", "args": {"TargetFile": "/data/../share/aerial/file.txt"}}}`, true, 0, "", ""},
		{"write to safe workspace", "share", `{"toolCall": {"name": "write_to_file", "args": {"TargetFile": "/data/scratch/workspace/file.txt"}}}`, false, 0, "", ""},
		{"mutating git checkout in share Cwd", "share", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "git checkout -b feature", "Cwd": "/share/aerial"}}}`, true, 0, "", ""},
		{"mutating git commit in share Cwd", "share", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "git commit -m 'test'", "Cwd": "/share/aerial"}}}`, true, 0, "", ""},
		{"mutating git branch -D in share Cwd", "share", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "git branch -D old", "Cwd": "/share/aerial-config"}}}`, true, 0, "", ""},
		{"read-only git status in share Cwd", "share", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "git status", "Cwd": "/share/aerial"}}}`, false, 0, "", ""},
		{"read-only git log in share Cwd", "share", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "git log -n 5", "Cwd": "/share/aerial"}}}`, false, 0, "", ""},
		{"git -C share checkout denied", "share", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "git -C /share/aerial checkout main", "Cwd": "/data"}}}`, true, 0, "", ""},
		{"git -C attached share checkout denied", "share", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "git -C/share/aerial --no-pager checkout main", "Cwd": "/data"}}}`, true, 0, "", ""},
		{"git --git-dir share checkout denied", "share", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "git --git-dir=/share/aerial/.git checkout main", "Cwd": "/data"}}}`, true, 0, "", ""},
		{"git --work-tree share branch -d denied", "share", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "git --work-tree=/share/aerial branch -d old", "Cwd": "/data"}}}`, true, 0, "", ""},
		{"git -C share diff allowed", "share", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "git -C /share/aerial diff", "Cwd": "/data"}}}`, false, 0, "", ""},
		{"file redirection into share", "share", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "echo 'bad' > /share/aerial/pwn.txt", "Cwd": "/data"}}}`, true, 0, "", ""},
		{"attached redirect into share", "share", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "echo 'bad' >/share/aerial/pwn.txt", "Cwd": "/data"}}}`, true, 0, "", ""},
		{"mutating binary rm targeting share", "share", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "rm -rf /share/aerial-config", "Cwd": "/data"}}}`, true, 0, "", ""},
		{"mutating binary in protected cwd", "share", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "touch foo.txt", "Cwd": "/share/aerial"}}}`, true, 0, "", ""},
		{"bash -c mutating rm in share", "share", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "bash -c 'rm -rf /share/aerial/file.txt'", "Cwd": "/data"}}}`, true, 0, "", ""},
		{"bash -c safe echo in share", "share", `{"toolCall": {"name": "run_command", "args": {"CommandLine": " ; bash -c 'echo ok'", "Cwd": "/data"}}}`, false, 0, "", ""},
		{"safe run_command allowed", "share", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "echo 'hello'", "Cwd": "/data"}}}`, false, 0, "", ""},
		{"schedule tool direct invocation", "schedule", `{"toolCall": {"name": "schedule", "args": {"CommandLine": "echo 1"}}}`, true, 0, "", ""},
		{"default_api:schedule invocation", "schedule", `{"toolCall": {"name": "default_api:schedule", "args": {"CommandLine": "echo 1"}}}`, true, 0, "", ""},
		{"sleep 10 command", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "sleep 10"}}}`, true, 0, "", ""},
		{"sleep 3 command", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "sleep 3"}}}`, true, 0, "", ""},
		{"sleep 1 command", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "sleep 1"}}}`, true, 0, "", ""},
		{"/bin/sleep 5 command", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "/bin/sleep 5"}}}`, true, 0, "", ""},
		{"chained sleep", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "make build && sleep 20"}}}`, true, 0, "", ""},
		{"semicolon chained sleep", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "echo 1; sleep 5; echo 2"}}}`, true, 0, "", ""},
		{"sleep in while loop", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "while true; do sleep 1; done"}}}`, true, 0, "", ""},
		{"sleep 0 allowed and overwrites WaitMsBeforeAsync", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "sleep 0"}}}`, false, 10000, "", ""},
		{"manage_task status denied", "schedule", `{"toolCall": {"name": "manage_task", "args": {"Action": "status", "TaskId": "t1"}}}`, true, 0, "", ""},
		{"manage_task quoted status denied", "schedule", `{"toolCall": {"name": "default_api:manage_task", "args": {"Action": "\"status\"", "TaskId": "t1"}}}`, true, 0, "", ""},
		{"manage_task list denied", "schedule", `{"toolCall": {"name": "manage_task", "args": {"Action": "list"}}}`, true, 0, "", ""},
		{"manage_task kill allowed", "schedule", `{"toolCall": {"name": "manage_task", "args": {"Action": "kill", "TaskId": "t1"}}}`, false, 0, "", ""},
		{"manage_subagents list denied", "schedule", `{"toolCall": {"name": "manage_subagents", "args": {"Action": "list"}}}`, true, 0, "", ""},
		{"manage_subagents kill allowed", "schedule", `{"toolCall": {"name": "manage_subagents", "args": {"Action": "kill"}}}`, false, 0, "", ""},
		{"view_file task log denied", "schedule", `{"toolCall": {"name": "view_file", "args": {"AbsolutePath": "/data/runtimes/discord/.gemini/antigravity-cli/brain/abc/.system_generated/tasks/task-1.log"}}}`, true, 0, "", ""},
		{"read_file task log denied", "schedule", `{"toolCall": {"name": "read_file", "args": {"Path": "/data/runtimes/discord/.gemini/antigravity-cli/brain/abc/.system_generated/tasks/task-1.log"}}}`, true, 0, "", ""},
		{"read tool task log denied", "schedule", `{"toolCall": {"name": "read", "args": {"file": "/data/runtimes/discord/.gemini/antigravity-cli/brain/a/.system_generated/tasks/task-1.log"}}}`, true, 0, "", ""},
		{"bash tool sleep denied", "schedule", `{"toolCall": {"name": "bash", "args": {"CommandLine": "sleep 5"}}}`, true, 0, "", ""},
		{"bash tool safe command allowed", "schedule", `{"toolCall": {"name": "bash", "args": {"CommandLine": "ls -la"}}}`, false, 10000, "", ""},
		{"run_command cat task log denied", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "cat /data/brain/abc/.system_generated/tasks/task-1.log | tail -n 20"}}}`, true, 0, "", ""},
		{"run_command 5000ms overwritten to 10000ms", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "ls -la", "WaitMsBeforeAsync": 5000}}}`, false, 10000, "", ""},
		{"run_command string 5000ms overwritten to 10000ms", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "ls -la", "WaitMsBeforeAsync": "5000"}}}`, false, 10000, "", ""},
		{"run_command invalid waitMs overwritten to 10000ms", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "ls -la", "WaitMsBeforeAsync": "bad"}}}`, false, 10000, "", ""},
		{"run_command 10000ms not overwritten", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "ls -la", "WaitMsBeforeAsync": 10000}}}`, false, 0, "", ""},
		{"run_command daemon not overwritten", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "ls -la", "WaitMsBeforeAsync": 500, "IsDaemon": true}}}`, false, 0, "", ""},
		{"python3 -c braced escaped quotes rewritten", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "python3 -c 'print(f\"{x[\\\"k\\\"]}\"); print('\\''ok'\\'')'", "WaitMsBeforeAsync": 10000}}}`, false, 0, `python3 -c 'print(f"{x["k"]}"); print('\''ok'\'')'`, ""},
		{"python3 -c nested f-string and rf prefix rewritten", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "python3 -c 'print(rf\"{len({1: x[\\\"k\\\"]})} {f\\\"{y[\\\"z\\\"]}\\\"}\")'", "WaitMsBeforeAsync": 10000}}}`, false, 0, `python3 -c 'print(rf"{len({1: x["k"]})} {f"{y["z"]}"}")'`, ""},
		{"python3 -c f-string escaped backslash and literal braces preserved", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "python3 -c 'print(f\"\\\"lit\\\" {{x}} {d[\\\"a\\\\\\\\\\\"]}\")'", "WaitMsBeforeAsync": 10000}}}`, false, 0, `python3 -c 'print(f"\"lit\" {{x}} {d["a\\\\"]}")'`, ""},
		{"python3 -c dict and json string escaped quotes untouched", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "python3 -c 'import json; d = {\"k\": \"a\\\"b\"}; json.loads(\"{\\\"k\\\": 1}\"); print(f\"{d[\"a\\\"b\"]}\")'", "WaitMsBeforeAsync": 10000}}}`, false, 0, "", ""},
		{"python3 -c unclosed single quote untouched", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "python3 -c 'print(f\"{x[\\\"k\\\"]}\")", "WaitMsBeforeAsync": 10000}}}`, false, 0, "", ""},
		{"non-python escaped quotes untouched", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "python3 script.py -c \"{\\\"k\\\"}\"", "WaitMsBeforeAsync": 10000}}}`, false, 0, "", ""},
		{"command with substring sleep in identifier", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "git log --grep='sleep fix'", "WaitMsBeforeAsync": 10000}}}`, false, 0, "", ""},
		{"python script with sleep in name", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "python3 check_sleep_timer.py", "WaitMsBeforeAsync": 10000}}}`, false, 0, "", ""},
		{"non-schedule non-sleep run_command", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "ls -la", "WaitMsBeforeAsync": 10000}}}`, false, 0, "", ""},
		{"all mode denies share violation", "all", `{"toolCall": {"name": "write_to_file", "args": {"TargetFile": "/share/aerial/evil.go"}}}`, true, 0, "", ""},
		{"live-state mode denies rm of live ssh config", "live-state", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "rm -f /data/ssh/config", "Cwd": "/data"}}}`, true, 0, "", ""},
		{"all mode denies claude write to live ssh config", "all", `{"session_id": "s1", "hook_event_name": "PreToolUse", "tool_name": "Write", "tool_input": {"file_path": "/data/ssh/config"}}`, true, 0, "", ""},
		{"all mode denies sleep violation", "all", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "sleep 5"}}}`, true, 0, "", ""},
		{"all mode denies manage_task status", "all", `{"toolCall": {"name": "manage_task", "args": {"Action": "status", "TaskId": "t1"}}}`, true, 0, "", ""},
		{"all mode denies manage_subagents list", "all", `{"toolCall": {"name": "manage_subagents", "args": {"Action": "list"}}}`, true, 0, "", ""},
		{"all mode denies unconstrained search", "all", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "find / -name secret"}}}`, true, 0, "", ""},
		{"all mode allows safe command and overwrites WaitMsBeforeAsync", "all", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "git status", "Cwd": "/data", "WaitMsBeforeAsync": 5000}}}`, false, 10000, "git status -sb", ""},
		{"claude bash git status rewritten without waitms overwrite", "all", `{"session_id": "s1", "hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": {"command": "git status"}}`, false, 0, "git status -sb", ""},
		{"claude share edit denied", "share", `{"session_id": "s1", "hook_event_name": "PreToolUse", "tool_name": "Edit", "tool_input": {"file_path": "/share/aerial/main.go"}}`, true, 0, "", ""},
		{"all mode preserves psql -A -w overwrite and WaitMsBeforeAsync", "all", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "psql -c \"\\dt\"", "Cwd": "/data"}}}`, false, 10000, `psql -A -w -c "\dt"`, ""},
		{"non-intercepted view_file", "all", `{"toolCall": {"name": "view_file", "args": {"AbsolutePath": "/share/aerial/README.md"}}}`, false, 0, "", ""},
		{"empty tool call", "all", `{"toolCall": {"name": "", "args": {}}}`, false, 0, "", ""},
		{"search mode denies unconstrained find", "search", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "find / -name foo"}}}`, true, 0, "", ""},
		{"search mode allows scoped grep", "search", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "grep -rn -m 20 --exclude-dir=.git foo services/eri"}}}`, false, 0, "", ""},
		{"commit mode allows safe commit command", "commit", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "git status"}}}`, false, 0, "", ""},
		{"commit mode denies secret in mcp tool call", "commit", `{"toolCall": {"name": "call_mcp_tool", "args": {"Arguments": "{\"token\":\"` + testPAT + `\"}"}}}`, true, 0, "", ""},
		{"all mode allows secret in outbound run_command", "all", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "curl -H 'Authorization: Bearer ` + testPAT + `' http://api.com"}}}`, false, 10000, "", ""},
		{"batch mode unscoped test denied", "batch", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "go test ./..."}}}`, true, 0, "", ""},
		{"schedule mode rewrites submodule go test and preserves -race", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "go test -race ./services/eri/pkg/...", "WaitMsBeforeAsync": 10000}}}`, false, 0, "go test -C services/eri -race ./pkg/...", ""},
		{"all mode rewrites submodule go test and preserves -race", "all", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "go test -race ./services/synapse/...", "WaitMsBeforeAsync": 5000}}}`, false, 10000, "go test -C services/synapse -race ./...", ""},
		{"python3 -c escaped char outside quotes", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "python3 -c 'print(f\"{x[\\\"k\\\"]}\")' \\ && true", "WaitMsBeforeAsync": 10000}}}`, false, 0, `python3 -c 'print(f"{x["k"]}")' \ && true`, ""},
		{"python3 -c unclosed fstring", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "python3 -c 'print(f\"{x)'", "WaitMsBeforeAsync": 10000}}}`, false, 0, "", ""},
		{"python3 -c unclosed quote", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "python3 -c 'print(\"abc)'", "WaitMsBeforeAsync": 10000}}}`, false, 0, "", ""},
		{"empty command in schedule", "schedule", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "   "}}}`, false, 10000, "", ""},
		{"empty tokens between semicolons in share", "share", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "echo 1; ; echo 2", "Cwd": "/data"}}}`, false, 0, "", ""},
		{"safe output redirect in share", "share", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "echo safe > /data/scratch/output.txt", "Cwd": "/data"}}}`, false, 0, "", ""},
		{"claude read small span expanded", "batch", `{"session_id": "s1", "hook_event_name": "PreToolUse", "tool_name": "Read", "tool_input": {"file_path": "/data/main.go", "offset": 10, "limit": 3}}`, false, 0, "", "/data/main.go"},
		{"claude short mcp tool denied as unparsed MCP shape", "all", `{"session_id": "s1", "hook_event_name": "PreToolUse", "tool_name": "mcp__short", "tool_input": {}}`, true, 0, "", ""},
		{"codex payload namespace resolves the MCP server", "commit", `{"session_id": "s1", "hook_event_name": "PreToolUse", "tool_name": "mcp_create", "namespace": "mcp__docket", "tool_input": {}}`, false, 0, "", ""},
		{"claude kernel click raw selector denied", "all", `{"session_id": "s1", "hook_event_name": "PreToolUse", "tool_name": "mcp__kernel__browser_click", "tool_input": {"target": "#nav-orders"}}`, true, 0, "", ""},
		{"claude kernel click snapshot ref allowed", "all", `{"session_id": "s1", "hook_event_name": "PreToolUse", "tool_name": "mcp__kernel__browser_click", "tool_input": {"target": "e42"}}`, false, 0, "", ""},
		{"claude victorialogs unbounded query denied", "all", `{"session_id": "s1", "hook_event_name": "PreToolUse", "tool_name": "mcp__victorialogs__query", "tool_input": {"query": "* | limit 10"}}`, true, 0, "", ""},
		{"claude victorialogs bounded query allowed", "search", `{"session_id": "s1", "hook_event_name": "PreToolUse", "tool_name": "mcp__victorialogs__query", "tool_input": {"query": "kubernetes.container_name:eri | limit 10", "start": "2026-11-12T00:00:00Z", "end": "2026-11-12T01:00:00Z"}}`, false, 0, "", ""},
		{"claude mcp tool call delegated to the egress scanner", "commit", `{"session_id": "s1", "hook_event_name": "PreToolUse", "tool_name": "mcp__github__add_issue_comment", "tool_input": {"body": "` + testPAT + `"}}`, false, 0, "", ""},
		{"claude bash relative rm in share cwd denied", "share", `{"session_id": "s1", "hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": {"command": "rm -rf scripts"}, "cwd": "/share/aerial"}`, true, 0, "", ""},
		{"claude bash relative rm in tmp cwd allowed", "share", `{"session_id": "s1", "hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": {"command": "rm -rf scripts"}, "cwd": "/tmp/work"}`, false, 0, "", ""},
		{"claude bash relative rm in live-state cwd denied", "live-state", `{"session_id": "s1", "hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": {"command": "rm -f config"}, "cwd": "/data/ssh"}`, true, 0, "", ""},
		{"claude bash git checkout in share cwd denied", "share", `{"session_id": "s1", "hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": {"command": "git checkout -b x"}, "cwd": "/share/aerial"}`, true, 0, "", ""},
		{"agy args Cwd wins over top-level cwd", "share", `{"toolCall": {"name": "run_command", "args": {"CommandLine": "rm -rf scripts", "Cwd": "/tmp/work"}}, "cwd": "/share/aerial"}`, false, 0, "", ""},
		{"claude mcp tool name normalized", "batch", `{"session_id": "s1", "hook_event_name": "PreToolUse", "tool_name": "mcp__server__bash", "tool_input": {"command": "git status"}}`, false, 0, "git status -sb", ""},
		{"codex exec_command denied in share", "share", `{"toolCall": {"name": "exec_command", "args": {"cmd": "touch evil.txt", "workdir": "/share/aerial"}}}`, true, 0, "", ""},
		{"codex shell command denied in share", "share", `{"toolCall": {"name": "shell", "args": {"CommandLine": "touch evil.txt", "Cwd": "/share/aerial"}}}`, true, 0, "", ""},
		{"codex apply_patch denied in share", "share", `{"toolCall": {"name": "apply_patch", "args": {"path": "/share/aerial/main.go"}}}`, true, 0, "", ""},
		{"codex apply_patch patch text targeting protected path denied", "share", "{\"toolCall\": {\"name\": \"apply_patch\", \"args\": {\"patch\": \"*** Update File: /share/aerial/main.go\\n@@ -1 +1 @@\"}}}", true, 0, "", ""},
		{"codex apply_patch patch text targeting workspace allowed", "share", "{\"toolCall\": {\"name\": \"apply_patch\", \"args\": {\"patch\": \"*** Update File: /data/scratch/main.go\\n@@ -1 +1 @@\"}}}", false, 0, "", ""},
		{"codex apply_patch relative path targeting protected path denied", "share", `{"toolCall": {"name": "apply_patch", "args": {"patch": "*** Update File: main.go\n@@ -1 +1 @@", "workdir": "/share/aerial"}}}`, true, 0, "", ""},
		{"codex apply_patch relative path in workspace allowed", "share", `{"toolCall": {"name": "apply_patch", "args": {"patch": "*** Update File: main.go\n@@ -1 +1 @@", "workdir": "/data/scratch"}}}`, false, 0, "", ""},
		{"codex apply_patch patch text targeting live state denied", "live-state", "{\"toolCall\": {\"name\": \"apply_patch\", \"args\": {\"patch\": \"*** Update File: /data/ssh/config\\n@@ -1 +1 @@\"}}}", true, 0, "", ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := runGuard(t, opts, tc.mode, tc.input)
			wantDecision := DecisionAllow
			if tc.wantDeny {
				wantDecision = DecisionDeny
			}
			require.Equal(t, wantDecision, d.Decision, "mode=%q input=%s: decision %v", tc.mode, tc.input, d)
			if tc.wantWaitMs > 0 {
				gotWait, _ := d.Overwrite["WaitMsBeforeAsync"].(float64)
				require.Equal(t, tc.wantWaitMs, int(gotWait), "mode=%q input=%s: Overwrite[WaitMsBeforeAsync]", tc.mode, tc.input)
			} else if d.Overwrite != nil {
				require.Nil(t, d.Overwrite["WaitMsBeforeAsync"], "mode=%q input=%s: unexpected WaitMsBeforeAsync overwrite", tc.mode, tc.input)
			}
			if tc.wantOverwriteCmd != "" {
				gotCmd, _ := d.Overwrite["CommandLine"].(string)
				require.Equal(t, tc.wantOverwriteCmd, gotCmd, "mode=%q input=%s: Overwrite[CommandLine]", tc.mode, tc.input)
			} else if d.Overwrite != nil {
				require.Nil(t, d.Overwrite["CommandLine"], "mode=%q input=%s: unexpected CommandLine overwrite", tc.mode, tc.input)
			}
			gotPath, _ := d.Overwrite["file_path"].(string)
			require.Equal(t, tc.wantFilePath, gotPath, "mode=%q input=%s: Overwrite[file_path]", tc.mode, tc.input)
		})
	}
}

func TestNewHTTPEgressScanner(t *testing.T) {
	t.Run("default uses cluster egress-proxy URL", func(t *testing.T) {
		t.Setenv("AERIAL_EGRESS_PROXY_URL", "")
		s := NewHTTPEgressScanner()
		require.NotNil(t, s)
		assert.Equal(t, "http://egress-proxy.default.svc.cluster.local:4029/internal/guard/egress-scan", s.URL)
		assert.Equal(t, EgressScanURL, s.URL)
	})

	t.Run("respects AERIAL_EGRESS_PROXY_URL override", func(t *testing.T) {
		t.Setenv("AERIAL_EGRESS_PROXY_URL", "http://127.0.0.1:4999/")
		s := NewHTTPEgressScanner()
		require.NotNil(t, s)
		assert.Equal(t, "http://127.0.0.1:4999/internal/guard/egress-scan", s.URL)
	})
}

func TestIsProtectedPath(t *testing.T) {
	t.Chdir(t.TempDir())

	tmp := t.TempDir()
	tempAerial := filepath.Join(tmp, "share", "aerial")
	require.NoError(t, os.MkdirAll(tempAerial, 0o755), "failed to create temp dir")
	existingFile := filepath.Join(tempAerial, "config.json")
	require.NoError(t, os.WriteFile(existingFile, []byte("{}"), 0o644), "failed to write test file")
	unrelated := filepath.Join(tmp, "other", "file.txt")

	tests := []struct {
		name string
		path string
		want bool
	}{
		{"empty path", "", false},
		{"whitespace path", "   ", false},
		{"nonexistent deep path", "/nonexistent/deep/nested/path/to/check/parent/loop", false},
		{"real share aerial", "/share/aerial", true},
		{"real share aerial child", "/share/aerial/main.go", true},
		{"real share aerial-config", "/share/aerial-config", true},
		{"real share aerial-config child", "/share/aerial-config/rules/foo.md", true},
		{"safe data path", "/data/scratch/workspace", false},
		{"relative safe path", "main.go", false},
		{"temp existing file", existingFile, false},
		{"unrelated file", unrelated, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, IsProtectedPath(tc.path), "IsProtectedPath(%q)", tc.path)
		})
	}
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) {
	return 0, errors.New("simulated read failure")
}

type panicReader struct{}

func (panicReader) Read([]byte) (int, error) {
	panic("simulated reader panic")
}

type errorWriter struct{}

func (errorWriter) Write([]byte) (int, error) {
	return 0, errors.New("simulated write failure")
}

func TestClaudeHookResponseFormatting(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		dec              *Decision
		toolInput        json.RawMessage
		wantPerm         string
		wantReason       string
		wantUpdatedInput map[string]any
	}{
		{"nil decision", nil, json.RawMessage(`{"command":"ls"}`), "allow", "", nil},
		{"deny decision", &Decision{Decision: DecisionDeny, Reason: "blocked reason", Overwrite: map[string]any{"CommandLine": "x"}}, json.RawMessage(`{"command":"ls"}`), "deny", "blocked reason", nil},
		{"allow without overwrite", &Decision{Decision: DecisionAllow}, json.RawMessage(`{"command":"ls"}`), "allow", "", nil},
		{
			"read range keeps file_path",
			&Decision{Decision: DecisionAllow, Overwrite: map[string]any{"StartLine": 150, "EndLine": 349}},
			json.RawMessage(`{"file_path":"/data/main.go","offset":200,"limit":5}`),
			"allow", "",
			map[string]any{"file_path": "/data/main.go", "offset": 150, "limit": 200},
		},
		{
			"bash command keeps extra fields",
			&Decision{Decision: DecisionAllow, Overwrite: map[string]any{"CommandLine": "git status -sb"}},
			json.RawMessage(`{"command":"git status","timeout":600000,"run_in_background":true,"description":"Show status"}`),
			"allow", "",
			map[string]any{"command": "git status -sb", "timeout": float64(600000), "run_in_background": true, "description": "Show status"},
		},
		{
			"bash command rewrites cmd when cmd key present without command key",
			&Decision{Decision: DecisionAllow, Overwrite: map[string]any{"CommandLine": "git status -sb"}},
			json.RawMessage(`{"cmd":"git status","timeout":600000}`),
			"allow", "",
			map[string]any{"cmd": "git status -sb", "timeout": float64(600000)},
		},
		{
			"wait-only overwrite drops agy key",
			&Decision{Decision: DecisionAllow, Overwrite: map[string]any{"WaitMsBeforeAsync": 10000}},
			json.RawMessage(`{"command":"make build","timeout":120000}`),
			"allow", "",
			map[string]any{"command": "make build", "timeout": float64(120000)},
		},
		{
			"arguments merged into top-level mcp input",
			&Decision{Decision: DecisionAllow, Overwrite: map[string]any{"Arguments": map[string]any{"fields": []string{"name", "path"}, "path": "README.md"}}},
			json.RawMessage(`{"owner":"acme","repo":"widgets","path":"docs/a.md"}`),
			"allow", "",
			map[string]any{"owner": "acme", "repo": "widgets", "path": "README.md", "fields": []string{"name", "path"}},
		},
		{
			"nil tool input yields translated keys only",
			&Decision{Decision: DecisionAllow, Overwrite: map[string]any{"CommandLine": "echo 123", "StartLine": 10, "EndLine": 25, "custom_key": "custom_val"}},
			nil,
			"allow", "",
			map[string]any{"command": "echo 123", "offset": 10, "limit": 16, "custom_key": "custom_val"},
		},
		{
			"invalid tool input treated as empty",
			&Decision{Decision: DecisionAllow, Overwrite: map[string]any{"CommandLine": "echo 1"}},
			json.RawMessage(`not-json`),
			"allow", "",
			map[string]any{"command": "echo 1"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			resp := FormatClaudeResponse(tc.dec, tc.toolInput)
			out := resp.HookSpecificOutput
			require.Equal(t, "PreToolUse", out.HookEventName, "hookEventName")
			require.Equal(t, tc.wantPerm, out.PermissionDecision, "permissionDecision")
			require.Equal(t, tc.wantReason, out.PermissionDecisionReason, "reason")
			require.Equal(t, tc.wantUpdatedInput, out.UpdatedInput, "updatedInput")
		})
	}
}

func TestGuardProcess_IOAndModes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		r       io.Reader
		w       io.Writer // nil captures the decision in a buffer
		mode    string
		expect  DecisionType
		wantErr bool
	}{
		{name: "failing reader fail-open", r: errorReader{}, mode: "all", expect: DecisionAllow},
		{name: "panic reader fail-open", r: panicReader{}, mode: "all", expect: DecisionAllow},
		{name: "panic recovery with failing writer", r: panicReader{}, w: errorWriter{}, mode: "all", wantErr: true},
		{name: "empty reader fail-open", r: strings.NewReader(""), mode: "all", expect: DecisionAllow},
		{name: "whitespace reader fail-open", r: strings.NewReader("   \n\t  "), mode: "all", expect: DecisionAllow},
		{name: "invalid json fail-open", r: strings.NewReader("invalid-json{"), mode: "all", expect: DecisionAllow},
		{name: "pre-invocation failing reader fail-open", r: errorReader{}, mode: "pre-invocation"},
		{name: "post-batch invalid json fail-open", r: strings.NewReader("invalid-json{"), mode: "post-batch"},
		{name: "pre-invocation valid payload", r: strings.NewReader(`{"conversationId":"c1","invocationNum":2}`), mode: "pre-invocation"},
		{
			name: "post-batch valid payload",
			r:    strings.NewReader(`{"conversationId":"c1","stepIdx":1,"toolCall":{"name":"edit_file","args":{"Path":"/tmp/a.go"}}}`),
			mode: "post-batch",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			w := tc.w
			if w == nil {
				w = &out
			}
			err := ProcessWithOptions(tc.r, w, tc.mode, testOptions(t))
			if tc.wantErr {
				require.Error(t, err, "ProcessWithOptions()")
				return
			}
			require.NoError(t, err, "ProcessWithOptions()")
			var d Decision
			require.NoError(t, json.Unmarshal(out.Bytes(), &d), "failed to unmarshal output %q", out.String())
			require.Equal(t, tc.expect, d.Decision, "decision")
		})
	}
}

func TestParseArgs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		raw           string
		wantFile      string
		wantCmd       string
		wantStartLine int
		wantEndLine   int
	}{
		{"nil bytes", "", "", "", 0, 0},
		{"empty json string", `""`, "", "", 0, 0},
		{"plain string", `"plain non-json string"`, "", "", 0, 0},
		{"string not json map", `"not-a-json-map"`, "", "", 0, 0},
		{"json string encoded object", `"{\"CommandLine\": \"echo 1\", \"Cwd\": \"/data\"}"`, "", "echo 1", 0, 0},
		{"direct map object", `{"path": "/tmp/test.go", "CommandLine": "cat test.go"}`, "/tmp/test.go", "cat test.go", 0, 0},
		{"claude snake_case fields", `{"file_path": "/tmp/claude.go", "command": "echo claude", "offset": 10, "limit": 20}`, "/tmp/claude.go", "echo claude", 10, 29},
		{"codex cmd and workdir fields", `{"cmd": "echo codex", "workdir": "/data/work"}`, "", "echo codex", 0, 0},
		{"arguments only object", `{"Arguments": {"token": "secret"}}`, "", "", 0, 0},
		{"arguments lowercase only object", `{"arguments": {"token": "secret"}}`, "", "", 0, 0},
		{"target file only", `{"TargetFile": "/tmp/target.go"}`, "/tmp/target.go", "", 0, 0},
		{"absolute path only", `{"AbsolutePath": "/tmp/abs.go"}`, "/tmp/abs.go", "", 0, 0},
		{"file only", `{"file": "/tmp/file.go"}`, "/tmp/file.go", "", 0, 0},
		{"offset only", `{"offset": 15}`, "", "", 15, 0},
		{"limit only", `{"limit": 25}`, "", "", 1, 25},
		{"patch only", `{"patch": "*** Update File: /tmp/patch.go\n"}`, "/tmp/patch.go", "", 0, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var raw []byte
			if tc.raw != "" {
				raw = []byte(tc.raw)
			}
			args := ParseArgs(raw)
			require.Equal(t, tc.wantFile, args.FilePath(), "ParseArgs(%s) file", tc.raw)
			if tc.wantCmd != "" {
				require.Equal(t, tc.wantCmd, args.CommandLine, "ParseArgs(%s) cmd", tc.raw)
			}
			if tc.wantStartLine > 0 {
				require.Equal(t, tc.wantStartLine, args.StartLine, "ParseArgs(%s) start", tc.raw)
			}
			if tc.wantEndLine > 0 {
				require.Equal(t, tc.wantEndLine, args.EndLine, "ParseArgs(%s) end", tc.raw)
			}
		})
	}
}

type payloadArgsCase struct {
	name          string
	payload       *Payload
	args          *ToolArgs
	wantClaude    bool
	wantAction    string
	wantDaemon    bool
	wantWaitMs    int
	wantNotifySec int
	wantFile      string
	wantHasAny    bool
	wantCmd       string
	wantCwd       string
	wantTargets   []string
}

func assertToolArgs(t *testing.T, tc payloadArgsCase) {
	t.Helper()
	require.Equal(t, tc.wantClaude, tc.payload.IsClaude(), "IsClaude()")
	tc.payload.Normalize()
	require.Equal(t, tc.wantAction, tc.args.NormalizedAction(), "NormalizedAction()")
	require.Equal(t, tc.wantDaemon, tc.args.IsDaemonBool(), "IsDaemonBool()")
	require.Equal(t, tc.wantWaitMs, tc.args.WaitMs(), "WaitMs()")
	require.Equal(t, tc.wantNotifySec, tc.args.NotificationTimeoutSec(), "NotificationTimeoutSec()")
	require.Equal(t, tc.wantFile, tc.args.FilePath(), "FilePath()")
	require.Equal(t, tc.wantHasAny, tc.args.hasAnyField(), "hasAnyField()")
	tc.args.Normalize()
	if tc.wantCmd != "" {
		require.Equal(t, tc.wantCmd, tc.args.CommandLine, "CommandLine")
	}
	if tc.wantCwd != "" {
		require.Equal(t, tc.wantCwd, tc.args.Cwd, "Cwd")
	}
	if tc.wantTargets != nil {
		require.Equal(t, tc.wantTargets, tc.args.TargetPaths(), "TargetPaths()")
	}
}

func TestPayloadAndToolArgsAccessors(t *testing.T) {
	t.Parallel()

	tests := []payloadArgsCase{
		{name: "nil instances"},
		{name: "empty instances", payload: &Payload{}, args: &ToolArgs{}},
		{name: "claude session id", payload: &Payload{SessionID: "s1"}, wantClaude: true},
		{
			name: "tool args populated",
			args: &ToolArgs{
				Action:            "\"STATUS\"",
				IsDaemon:          json.RawMessage("true"),
				WaitMsBeforeAsync: json.RawMessage("5000"),
				FilePathSnake:     "/tmp/snake.go",
			},
			wantAction: "status",
			wantDaemon: true,
			wantWaitMs: 5000,
			wantFile:   "/tmp/snake.go",
			wantHasAny: true,
		},
		{
			name: "tool args unparseable wait ms and daemon string",
			args: &ToolArgs{
				IsDaemon:          json.RawMessage("\"TRUE\""),
				WaitMsBeforeAsync: json.RawMessage("\"invalid\""),
			},
			wantDaemon: true,
			wantHasAny: true,
		},
		{
			name: "tool args notification timeout only",
			args: &ToolArgs{
				NotificationTimeoutSeconds: json.RawMessage(`"90"`),
			},
			wantNotifySec: 90,
			wantHasAny:    true,
		},
		{
			name: "tool args notification timeout numeric and unparseable",
			args: &ToolArgs{
				NotificationTimeoutSeconds: json.RawMessage(`"bad"`),
			},
			wantNotifySec: 0,
			wantHasAny:    true,
		},
		{
			name: "tool args codex cmd and workdir",
			args: &ToolArgs{
				Cmd:     "echo codex",
				Workdir: "/data/codex",
			},
			wantHasAny: true,
			wantCmd:    "echo codex",
			wantCwd:    "/data/codex",
		},
		{
			name: "tool args patch text all diff headers",
			args: &ToolArgs{
				Patch: "*** Delete File: /data/del.go\n*** Move from: /data/src.go\n*** Move to: /data/dst.go\n--- a/data/old.go\n+++ b/data/new.go\n+++ /dev/null\n",
			},
			wantHasAny:  true,
			wantFile:    "/data/del.go",
			wantTargets: []string{"/data/del.go", "/data/src.go", "/data/dst.go", "data/old.go", "data/new.go"},
		},
		{
			name: "tool args target file precedence",
			args: &ToolArgs{
				TargetFile:   "/data/target.go",
				AbsolutePath: "/data/abs.go",
			},
			wantHasAny: true,
			wantFile:   "/data/target.go",
		},
		{
			name: "tool args absolute path precedence",
			args: &ToolArgs{
				AbsolutePath: "/data/abs.go",
				File:         "/data/file.go",
			},
			wantHasAny: true,
			wantFile:   "/data/abs.go",
		},
		{
			name: "tool args file fallback",
			args: &ToolArgs{
				File: "/data/file.go",
			},
			wantHasAny: true,
			wantFile:   "/data/file.go",
		},
		{
			name: "tool args input patch text with protected priority",
			args: &ToolArgs{
				Input: "*** Add File: /data/safe.go\n*** Update File: /share/aerial/protected.go\n",
			},
			wantHasAny: true,
			wantFile:   "/share/aerial/protected.go",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertToolArgs(t, tc)
		})
	}
}

func TestOptionsFromEnv(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		env           map[string]string
		wantBatchDir  string
		wantCustomDir string
		wantSQL       bool
		wantScratch   string
		wantSteerer   bool
		wantDaemonID  string
	}{
		{"empty env uses defaults", nil, "/tmp/aerial-batch-guard", "", false, "", false, ""},
		{"overrides carried through", map[string]string{"AERIAL_BATCH_GUARD_DIR": "/tmp/guard-test", EnvCustomHooksDir: "/tmp/custom-hooks", "PGHOST": "127.0.0.1", "PGPORT": "1", "SCRATCH_DIR": "/tmp/s"}, "/tmp/guard-test", "/tmp/custom-hooks", true, "/tmp/s", false, ""},
		{"daemon id sets steerer", map[string]string{"ERI_DAEMON_ID": "daemon-alpha", "HOME": "/tmp/rt"}, "/tmp/aerial-batch-guard", "/tmp/rt/.gemini/config/hooks/custom", false, "", true, "daemon-alpha"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			opts := OptionsFromEnv(mapEnv(tc.env))
			require.Equal(t, tc.wantBatchDir, opts.BatchDir, "OptionsFromEnv BatchDir")
			require.Equal(t, tc.wantCustomDir, opts.CustomHooksDir, "OptionsFromEnv CustomHooksDir")
			require.Equal(t, tc.wantSQL, opts.SQL != nil, "OptionsFromEnv SQL configured")
			require.Equal(t, tc.wantScratch, opts.Getenv("SCRATCH_DIR"), "OptionsFromEnv SCRATCH_DIR")
			scanner, ok := opts.EgressScanner.(*HTTPEgressScanner)
			require.True(t, ok, "OptionsFromEnv EgressScanner = %#v, want *HTTPEgressScanner", opts.EgressScanner)
			require.Equal(t, "http://egress-proxy.default.svc.cluster.local:4029/internal/guard/egress-scan", scanner.URL, "OptionsFromEnv EgressScanner URL")
			require.NotNil(t, scanner.Client, "OptionsFromEnv EgressScanner client")
			require.Equal(t, 2*time.Second, scanner.Client.Timeout, "OptionsFromEnv EgressScanner timeout")
			if tc.wantSteerer {
				httpSteerer, ok := opts.Steerer.(*HTTPTurnSteerer)
				require.True(t, ok, "OptionsFromEnv Steerer = %#v, want *HTTPTurnSteerer", opts.Steerer)
				require.NotNil(t, httpSteerer, "OptionsFromEnv Steerer")
				require.Equal(t, SteerDrainURL, httpSteerer.Endpoint, "OptionsFromEnv Steerer endpoint")
				require.Equal(t, tc.wantDaemonID, httpSteerer.DaemonID, "OptionsFromEnv Steerer daemonID")
			} else {
				require.Nil(t, opts.Steerer, "OptionsFromEnv Steerer")
			}
		})
	}
	t.Run("nil getenv fallback", func(t *testing.T) {
		t.Parallel()
		opts := OptionsFromEnv(nil)
		require.Equal(t, DefaultBatchDir, opts.BatchDir, "OptionsFromEnv(nil) batch dir")
		require.Nil(t, opts.Steerer, "OptionsFromEnv(nil) steerer")
	})
}

func TestHTTPTurnSteerer_DrainPending(t *testing.T) {
	t.Parallel()
	t.Run("invalid URL fails open", func(t *testing.T) {
		t.Parallel()
		invalidURL := &HTTPTurnSteerer{Endpoint: "http://[::1]:namedport", DaemonID: "d1"}
		assert.Nil(t, invalidURL.DrainPending(context.Background(), Payload{ConversationID: "c1"}), "expected nil for invalid request URL")
	})

	t.Run("nil client default", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"prompts":["default client ok"]}`))
		}))
		defer srv.Close()

		steerer := &HTTPTurnSteerer{
			Endpoint: srv.URL,
			DaemonID: "test-daemon",
			Client:   nil, // exercises client == nil fallback to http.DefaultClient
		}
		prompts := steerer.DrainPending(context.Background(), Payload{ConversationID: "c1"})
		assert.Equal(t, []string{"default client ok"}, prompts, "DrainPending(ctx, ...)")
	})

	tests := []struct {
		name        string
		statusCode  int
		respBody    string
		hangServer  bool
		wantPrompts []string
	}{
		{
			name:        "valid prompts returned",
			statusCode:  http.StatusOK,
			respBody:    `{"prompts": ["first prompt", "second prompt"]}`,
			wantPrompts: []string{"first prompt", "second prompt"},
		},
		{
			name:        "whitespace prompts filtered",
			statusCode:  http.StatusOK,
			respBody:    `{"prompts": ["  valid  ", "   ", ""]}`,
			wantPrompts: []string{"valid"},
		},
		{
			name:        "non-200 status fails open",
			statusCode:  http.StatusInternalServerError,
			respBody:    `{"error": "fail"}`,
			wantPrompts: nil,
		},
		{
			name:        "malformed json fails open",
			statusCode:  http.StatusOK,
			respBody:    `{invalid-json`,
			wantPrompts: nil,
		},
		{
			name:        "server timeout fails open",
			statusCode:  http.StatusOK,
			hangServer:  true,
			wantPrompts: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			hangCh := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.hangServer {
					<-hangCh
					return
				}
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.respBody))
			}))
			defer srv.Close()
			defer close(hangCh)

			steerer := &HTTPTurnSteerer{
				Endpoint: srv.URL,
				DaemonID: "test-daemon",
				Client:   srv.Client(),
			}

			prompts := steerer.DrainPending(context.Background(), Payload{ConversationID: "c1"})
			require.Equal(t, tc.wantPrompts, prompts, "DrainPending()")
		})
	}
}

type invocationSteerCase struct {
	name         string
	inputPayload string
	serverStatus int
	serverBody   string
	withSteerer  bool
	wantSteps    []string
	wantCalls    int
}

func runInvocationSteerCase(t *testing.T, tc invocationSteerCase) {
	t.Helper()
	opts := testOptions(t)
	var calls atomic.Int32
	if tc.withSteerer {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.WriteHeader(tc.serverStatus)
			_, _ = w.Write([]byte(tc.serverBody))
		}))
		defer srv.Close()
		opts.Steerer = &HTTPTurnSteerer{Endpoint: srv.URL, DaemonID: "d1", Client: srv.Client()}
	}

	var out bytes.Buffer
	require.NoError(t, ProcessWithOptions(strings.NewReader(tc.inputPayload), &out, "pre-invocation", opts), "ProcessWithOptions error")
	var invResp InvocationResponse
	require.NoError(t, json.Unmarshal(out.Bytes(), &invResp), "Unmarshal(InvocationResponse) error")
	gotSteps := make([]string, 0, len(invResp.InjectSteps))
	for _, step := range invResp.InjectSteps {
		gotSteps = append(gotSteps, step.UserMessage)
	}
	if len(tc.wantSteps) == 0 {
		require.Empty(t, gotSteps, "InjectSteps")
	} else {
		require.Equal(t, tc.wantSteps, gotSteps, "InjectSteps")
	}
	require.Equal(t, tc.wantCalls, int(calls.Load()), "drain server calls")
}

type claudeSteerCase struct {
	name         string
	inputPayload string
	serverStatus int
	serverBody   string
	withSteerer  bool
	wantDecision string
	wantContext  string
	wantCalls    int
}

func runClaudeSteerCase(t *testing.T, tc claudeSteerCase) {
	t.Helper()
	opts := testOptions(t)
	var calls atomic.Int32
	if tc.withSteerer {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.WriteHeader(tc.serverStatus)
			_, _ = w.Write([]byte(tc.serverBody))
		}))
		defer srv.Close()
		opts.Steerer = &HTTPTurnSteerer{Endpoint: srv.URL, DaemonID: "d1", Client: srv.Client()}
	}

	var out bytes.Buffer
	require.NoError(t, ProcessWithOptions(strings.NewReader(tc.inputPayload), &out, "all", opts), "ProcessWithOptions error")
	var claudeResp ClaudeHookResponse
	require.NoError(t, json.Unmarshal(out.Bytes(), &claudeResp), "Unmarshal(ClaudeHookResponse) error")
	assert.Equal(t, tc.wantDecision, claudeResp.HookSpecificOutput.PermissionDecision, "PermissionDecision")
	assert.Equal(t, tc.wantContext, claudeResp.HookSpecificOutput.AdditionalContext, "AdditionalContext")
	require.Equal(t, tc.wantCalls, int(calls.Load()), "drain server calls")
}

func TestProcessWithOptions_Invocation(t *testing.T) {
	t.Parallel()
	tests := []invocationSteerCase{
		{
			name:         "invocationNum 1 ignores steerer",
			inputPayload: `{"conversationId": "c1", "invocationNum": 1}`,
			serverStatus: http.StatusOK,
			serverBody:   `{"prompts": ["steering text"]}`,
			withSteerer:  true,
			wantSteps:    nil,
			wantCalls:    0,
		},
		{
			name:         "invocationNum 2 injects steerer steps",
			inputPayload: `{"conversationId": "c1", "invocationNum": 2}`,
			serverStatus: http.StatusOK,
			serverBody:   `{"prompts": ["steer msg 1", "steer msg 2"]}`,
			withSteerer:  true,
			wantSteps:    []string{"steer msg 1", "steer msg 2"},
			wantCalls:    1,
		},
		{
			name:         "invocationNum 2 with nil steerer",
			inputPayload: `{"conversationId": "c1", "invocationNum": 2}`,
			withSteerer:  false,
			wantSteps:    nil,
			wantCalls:    0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runInvocationSteerCase(t, tc)
		})
	}
}

func TestProcessWithOptions_Claude(t *testing.T) {
	t.Parallel()
	tests := []claudeSteerCase{
		{
			name:         "allowed injects additional context",
			inputPayload: `{"session_id": "sess-1", "hook_event_name": "PreToolUse", "tool_name": "run_command", "tool_input": {"CommandLine": "echo safe", "Cwd": "/data"}}`,
			serverStatus: http.StatusOK,
			serverBody:   `{"prompts": ["prompt A", "prompt B"]}`,
			withSteerer:  true,
			wantDecision: "allow",
			wantContext:  "prompt A\n\nprompt B",
			wantCalls:    1,
		},
		{
			name:         "allowed with empty steerer",
			inputPayload: `{"session_id": "sess-1", "hook_event_name": "PreToolUse", "tool_name": "run_command", "tool_input": {"CommandLine": "echo safe", "Cwd": "/data"}}`,
			serverStatus: http.StatusOK,
			serverBody:   `{"prompts": []}`,
			withSteerer:  true,
			wantDecision: "allow",
			wantContext:  "",
			wantCalls:    1,
		},
		{
			name:         "allowed with nil steerer",
			inputPayload: `{"session_id": "sess-1", "hook_event_name": "PreToolUse", "tool_name": "run_command", "tool_input": {"CommandLine": "echo safe", "Cwd": "/data"}}`,
			withSteerer:  false,
			wantDecision: "allow",
			wantContext:  "",
			wantCalls:    0,
		},
		{
			name:         "denied does not inject context",
			inputPayload: `{"session_id": "sess-1", "hook_event_name": "PreToolUse", "tool_name": "write_to_file", "tool_input": {"TargetFile": "/share/aerial/main.go"}}`,
			serverStatus: http.StatusOK,
			serverBody:   `{"prompts": ["prompt should not appear"]}`,
			withSteerer:  true,
			wantDecision: "deny",
			wantContext:  "",
			wantCalls:    0,
		},
		{
			name:         "allowed subagent does not inject context",
			inputPayload: `{"session_id": "sess-1", "agent_id": "subagent-1", "hook_event_name": "PreToolUse", "tool_name": "run_command", "tool_input": {"CommandLine": "echo safe", "Cwd": "/data"}}`,
			serverStatus: http.StatusOK,
			serverBody:   `{"prompts": ["prompt should stay queued"]}`,
			withSteerer:  true,
			wantDecision: "allow",
			wantContext:  "",
			wantCalls:    0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runClaudeSteerCase(t, tc)
		})
	}
}

func TestProcessWithOptions(t *testing.T) {
	t.Parallel()

	t.Run("general tool mode with steerer", func(t *testing.T) {
		t.Parallel()
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"prompts": ["some prompt"]}`))
		}))
		defer srv.Close()

		opts := testOptions(t)
		opts.Steerer = &HTTPTurnSteerer{Endpoint: srv.URL, DaemonID: "d1", Client: srv.Client()}

		var out bytes.Buffer
		inputPayload := `{"toolCall": {"name": "run_command", "args": {"CommandLine": "echo hi", "Cwd": "/data"}}, "conversationId": "c1"}`
		require.NoError(t, ProcessWithOptions(strings.NewReader(inputPayload), &out, "all", opts), "ProcessWithOptions error")
		var d Decision
		require.NoError(t, json.Unmarshal(out.Bytes(), &d), "Unmarshal(Decision) error")
		assert.Equal(t, DecisionAllow, d.Decision, "Decision")
		assert.Equal(t, 0, int(calls.Load()), "drain server calls")
	})

	t.Run("nil getenv fallback in options", func(t *testing.T) {
		t.Parallel()
		var out bytes.Buffer
		opts := Options{BatchDir: t.TempDir()} // Getenv is nil
		inputPayload := `{"toolCall": {"name": "view_file", "args": {"AbsolutePath": "/tmp/a.go", "StartLine": 10, "EndLine": 12}}, "conversationId": "c1"}`
		err := ProcessWithOptions(strings.NewReader(inputPayload), &out, "batch", opts)
		require.NoError(t, err, "unexpected error with nil Getenv")
		var d Decision
		require.NoError(t, json.Unmarshal(out.Bytes(), &d), "Unmarshal(Decision) error")
		assert.Equal(t, DecisionAllow, d.Decision, "Decision")
		assert.NotNil(t, d.Overwrite["StartLine"], "expected expanded StartLine overwrite from minAnchorReadLines(noEnv), got %v", d.Overwrite)
		assert.NotNil(t, d.Overwrite["EndLine"], "expected expanded EndLine overwrite from minAnchorReadLines(noEnv), got %v", d.Overwrite)
	})
}

func TestCheckSchedule(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		payload  Payload
		args     ToolArgs
		wantDeny bool
	}{
		{
			name:     "task log file read denied",
			payload:  Payload{ToolCall: ToolCall{Name: "read_file"}},
			args:     ToolArgs{Path: "/data/brain/conv/.system_generated/tasks/task-1.log"},
			wantDeny: true,
		},
		{
			name:     "safe run_command allowed",
			payload:  Payload{ToolCall: ToolCall{Name: "run_command"}},
			args:     ToolArgs{CommandLine: "echo hello"},
			wantDeny: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := CheckSchedule(tc.payload, tc.args)
			wantDecision := DecisionAllow
			if tc.wantDeny {
				wantDecision = DecisionDeny
			}
			require.Equal(t, wantDecision, d.Decision)
			if tc.wantDeny {
				require.NotEmpty(t, d.Reason, "expected non-empty denial reason")
			}
		})
	}
}
