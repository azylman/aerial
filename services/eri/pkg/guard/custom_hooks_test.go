package guard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeCustomHookFixture(t *testing.T, dir, name string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(p, []byte("#!/bin/sh\n"), mode))
	return p
}

func TestGetCustomHooksDir(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{name: "empty env", env: nil, want: ""},
		{name: "home fallback", env: map[string]string{"HOME": "/data/runtimes/discord"}, want: "/data/runtimes/discord/.gemini/config/hooks/custom"},
		{name: "explicit override beats home", env: map[string]string{"HOME": "/data/runtimes/discord", EnvCustomHooksDir: "/tmp/my-hooks"}, want: "/tmp/my-hooks"},
		{name: "whitespace override falls back to home", env: map[string]string{"HOME": "/data/runtimes/discord", EnvCustomHooksDir: "   "}, want: "/data/runtimes/discord/.gemini/config/hooks/custom"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, GetCustomHooksDir(mapEnv(tc.env)))
		})
	}
}

func TestCheckCustomHooks_SkipsIneligibleEntries(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeCustomHookFixture(t, dir, "README.md", 0o644)
	writeCustomHookFixture(t, dir, ".hidden.sh", 0o755)
	writeCustomHookFixture(t, dir, "hooks.json", 0o755)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "subdir"), 0o755))
	require.NoError(t, os.Symlink(filepath.Join(dir, "missing.sh"), filepath.Join(dir, "broken.sh")))

	called := false
	opts := Options{
		CustomHooksDir: dir,
		CustomHookRunner: func(_ context.Context, _ string, _ []byte) ([]byte, []byte, error) {
			called = true
			return nil, nil, nil
		},
	}
	d := CheckCustomHooks(Payload{ToolCall: ToolCall{Name: "run_command"}}, ToolArgs{}, opts)
	assert.Equal(t, DecisionAllow, d.Decision)
	assert.False(t, called)

	t.Run("missing dir allows without invoking runner", func(t *testing.T) {
		t.Parallel()
		d := CheckCustomHooks(Payload{ToolCall: ToolCall{Name: "run_command"}}, ToolArgs{}, Options{
			CustomHooksDir: filepath.Join(t.TempDir(), "does-not-exist"),
			CustomHookRunner: func(_ context.Context, _ string, _ []byte) ([]byte, []byte, error) {
				assert.Fail(t, "runner must not be invoked when directory is missing")
				return nil, nil, nil
			},
		})
		assert.Equal(t, DecisionAllow, d.Decision)
	})
}

func TestCheckCustomHooks_InputNormalization(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		rawPayload string
		wantServer string
		wantTool   string
		wantArgs   string
		wantMCPNil bool
	}{
		{
			name:       "agy call_mcp_tool",
			rawPayload: `{"conversationId":"c1","toolCall":{"name":"call_mcp_tool","args":{"ServerName":"google","ToolName":"send_gmail_message","Arguments":{"to":"a@example.com"}}}}`,
			wantServer: "google",
			wantTool:   "send_gmail_message",
			wantArgs:   `{"to":"a@example.com"}`,
		},
		{
			name:       "claude prefixed mcp tool",
			rawPayload: `{"session_id":"s1","hook_event_name":"PreToolUse","tool_name":"mcp__google__send_gmail_message","tool_input":{"to":"b@example.com"}}`,
			wantServer: "google",
			wantTool:   "send_gmail_message",
			wantArgs:   `{"to":"b@example.com"}`,
		},
		{
			name:       "codex namespaced mcp tool",
			rawPayload: `{"session_id":"s2","namespace":"mcp__google","tool_name":"send_gmail_message","tool_input":{"to":"c@example.com"}}`,
			wantServer: "google",
			wantTool:   "send_gmail_message",
			wantArgs:   `{"to":"c@example.com"}`,
		},
		{
			name:       "native run_command has nil mcp",
			rawPayload: `{"conversationId":"c2","toolCall":{"name":"run_command","args":{"CommandLine":"echo hi","Cwd":"/tmp"}}}`,
			wantMCPNil: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeCustomHookFixture(t, dir, "01-inspect.sh", 0o755)
			var captured customHookInput
			opts := Options{
				CustomHooksDir: dir,
				CustomHookRunner: func(_ context.Context, _ string, input []byte) ([]byte, []byte, error) {
					require.NoError(t, json.Unmarshal(input, &captured))
					return []byte(`{"decision":"allow"}`), nil, nil
				},
			}
			var out bytes.Buffer
			require.NoError(t, ProcessWithOptions(strings.NewReader(tc.rawPayload), &out, string(ModeCustom), opts))
			if tc.wantMCPNil {
				assert.Nil(t, captured.MCP)
				assert.Empty(t, captured.MCPCalls)
				assert.Equal(t, "/tmp", captured.Cwd)
				return
			}
			require.NotNil(t, captured.MCP)
			assert.Equal(t, tc.wantServer, captured.MCP.Server)
			assert.Equal(t, tc.wantTool, captured.MCP.Tool)
			assert.JSONEq(t, tc.wantArgs, string(captured.MCP.Arguments))
			require.Len(t, captured.MCPCalls, 1)
			assert.Equal(t, *captured.MCP, captured.MCPCalls[0])
		})
	}
}

func TestCheckCustomHooks_CodexExecMCPCalls(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		raw       string
		wantCalls []string
	}{
		{
			name:      "surfaces distinct sorted non-infisical mcp calls",
			raw:       `{"session_id":"s3","tool_name":"exec","tool_input":{"input":"await tools.mcp__google__send_gmail_message({to:\"x\"}); await tools.mcp__docket__create({}); await tools.mcp__infisical__get_secret({});"}}`,
			wantCalls: []string{"docket/create", "google/send_gmail_message"},
		},
		{
			name:      "non-mcp exec carries no mcp data",
			raw:       `{"session_id":"s4","tool_name":"exec","tool_input":{"input":"console.log(1 + 1)"}}`,
			wantCalls: []string{},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeCustomHookFixture(t, dir, "01-inspect.sh", 0o755)
			var captured customHookInput
			opts := Options{
				CustomHooksDir: dir,
				CustomHookRunner: func(_ context.Context, _ string, input []byte) ([]byte, []byte, error) {
					require.NoError(t, json.Unmarshal(input, &captured))
					return []byte(`{"decision":"allow"}`), nil, nil
				},
			}
			var out bytes.Buffer
			require.NoError(t, ProcessWithOptions(strings.NewReader(tc.raw), &out, string(ModeCustom), opts))
			assert.Nil(t, captured.MCP)
			got := make([]string, 0, len(captured.MCPCalls))
			for _, c := range captured.MCPCalls {
				got = append(got, c.Server+"/"+c.Tool)
			}
			assert.Equal(t, tc.wantCalls, got)
		})
	}
}

func TestCheckCustomHooks_DecisionsAndFailClosed(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		stdout     string
		stderr     string
		err        error
		want       DecisionType
		wantReason string
	}{
		{name: "empty stdout allows", stdout: "", want: DecisionAllow},
		{name: "explicit allow JSON", stdout: `{"decision":"allow"}`, want: DecisionAllow},
		{name: "empty decision defaults allow", stdout: `{}`, want: DecisionAllow},
		{name: "deny JSON preserves reason", stdout: `{"decision":"deny","reason":"blocked recipient"}`, want: DecisionDeny, wantReason: "blocked recipient"},
		{name: "deny JSON without reason fills default", stdout: `{"decision":"deny"}`, want: DecisionDeny, wantReason: `denied by custom hook "policy.sh"`},
		{name: "unknown decision denies", stdout: `{"decision":"maybe"}`, want: DecisionDeny, wantReason: `unknown decision "maybe"`},
		{name: "invalid JSON denies", stdout: `not json`, want: DecisionDeny, wantReason: "returned invalid JSON"},
		{name: "non-zero exit uses stderr", stderr: "recipient not allowlisted\n", err: errors.New("exit status 2"), want: DecisionDeny, wantReason: "recipient not allowlisted"},
		{name: "non-zero exit without stderr reports error", err: errors.New("exit status 1"), want: DecisionDeny, wantReason: "exit status 1"},
		{name: "deadline exceeded denies as timeout", err: context.DeadlineExceeded, want: DecisionDeny, wantReason: "timed out"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeCustomHookFixture(t, dir, "policy.sh", 0o755)
			opts := Options{
				CustomHooksDir: dir,
				CustomHookRunner: func(_ context.Context, _ string, _ []byte) ([]byte, []byte, error) {
					return []byte(tc.stdout), []byte(tc.stderr), tc.err
				},
			}
			d := CheckCustomHooks(Payload{ToolCall: ToolCall{Name: "run_command"}}, ToolArgs{}, opts)
			assert.Equal(t, tc.want, d.Decision)
			if tc.wantReason != "" {
				assert.Contains(t, d.Reason, tc.wantReason)
			}
		})
	}
}

func TestCheckCustomHooks_OrderingOverwriteAndShortCircuit(t *testing.T) {
	t.Parallel()
	t.Run("runs sorted and chains overwrites", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCustomHookFixture(t, dir, "02-second.sh", 0o755)
		writeCustomHookFixture(t, dir, "01-first.sh", 0o755)

		var order []string
		var secondSawCommand string
		opts := Options{
			CustomHooksDir: dir,
			CustomHookRunner: func(_ context.Context, scriptPath string, input []byte) ([]byte, []byte, error) {
				base := filepath.Base(scriptPath)
				order = append(order, base)
				if base == "01-first.sh" {
					return []byte(`{"decision":"allow","overwrite":{"CommandLine":"echo rewritten"}}`), nil, nil
				}
				var in customHookInput
				require.NoError(t, json.Unmarshal(input, &in))
				var parsed map[string]any
				require.NoError(t, json.Unmarshal(in.ToolCall.Args, &parsed))
				secondSawCommand, _ = parsed["CommandLine"].(string)
				return []byte(`{"decision":"allow","overwrite":{"WaitMsBeforeAsync":5000}}`), nil, nil
			},
		}
		payload := Payload{ToolCall: ToolCall{Name: "run_command", Args: json.RawMessage(`{"CommandLine":"echo orig"}`)}}
		d := CheckCustomHooks(payload, ToolArgs{CommandLine: "echo orig"}, opts)
		assert.Equal(t, DecisionAllow, d.Decision)
		assert.Equal(t, []string{"01-first.sh", "02-second.sh"}, order)
		assert.Equal(t, "echo rewritten", secondSawCommand)
		assert.Equal(t, "echo rewritten", d.Overwrite["CommandLine"])
		assert.Equal(t, float64(5000), d.Overwrite["WaitMsBeforeAsync"])
	})

	t.Run("short-circuits on first deny", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCustomHookFixture(t, dir, "01-deny.sh", 0o755)
		writeCustomHookFixture(t, dir, "02-after.sh", 0o755)
		var order []string
		opts := Options{
			CustomHooksDir: dir,
			CustomHookRunner: func(_ context.Context, scriptPath string, _ []byte) ([]byte, []byte, error) {
				order = append(order, filepath.Base(scriptPath))
				return []byte(`{"decision":"deny","reason":"stop"}`), nil, nil
			},
		}
		d := CheckCustomHooks(Payload{ToolCall: ToolCall{Name: "run_command"}}, ToolArgs{}, opts)
		assert.Equal(t, DecisionDeny, d.Decision)
		assert.Equal(t, "stop", d.Reason)
		assert.Equal(t, []string{"01-deny.sh"}, order)
	})
}

func TestCheckCustomHooks_ModeRoutingAndContextTimeout(t *testing.T) {
	t.Parallel()
	t.Run("mode all denies via custom hook using claude format", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCustomHookFixture(t, dir, "01-email-policy.sh", 0o755)
		opts := Options{
			BatchDir:       t.TempDir(),
			CustomHooksDir: dir,
			CustomHookRunner: func(_ context.Context, _ string, _ []byte) ([]byte, []byte, error) {
				return []byte(`{"decision":"deny","reason":"external recipient blocked"}`), nil, nil
			},
		}
		var out bytes.Buffer
		in := `{"session_id":"s1","hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"echo hi"}}`
		require.NoError(t, ProcessWithOptions(strings.NewReader(in), &out, string(ModeAll), opts))
		var resp ClaudeHookResponse
		require.NoError(t, json.Unmarshal(out.Bytes(), &resp))
		assert.Equal(t, "deny", resp.HookSpecificOutput.PermissionDecision)
		assert.Equal(t, "external recipient blocked", resp.HookSpecificOutput.PermissionDecisionReason)
	})

	t.Run("chain shares one deadline and stops before next script once expired", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCustomHookFixture(t, dir, "01-first.sh", 0o755)
		writeCustomHookFixture(t, dir, "02-second.sh", 0o755)
		var deadlines []time.Time
		var calls []string
		opts := Options{
			CustomHooksDir:    dir,
			CustomHookTimeout: 200 * time.Millisecond,
			CustomHookRunner: func(ctx context.Context, scriptPath string, _ []byte) ([]byte, []byte, error) {
				dl, ok := ctx.Deadline()
				require.True(t, ok)
				deadlines = append(deadlines, dl)
				calls = append(calls, filepath.Base(scriptPath))
				return []byte(`{"decision":"allow"}`), nil, nil
			},
		}
		d := CheckCustomHooks(Payload{ToolCall: ToolCall{Name: "run_command"}}, ToolArgs{}, opts)
		assert.Equal(t, DecisionAllow, d.Decision)
		assert.Equal(t, []string{"01-first.sh", "02-second.sh"}, calls)
		require.Len(t, deadlines, 2)
		assert.Equal(t, deadlines[0], deadlines[1])

		calls = nil
		expireOpts := Options{
			CustomHooksDir:    dir,
			CustomHookTimeout: 5 * time.Millisecond,
			CustomHookRunner: func(ctx context.Context, scriptPath string, _ []byte) ([]byte, []byte, error) {
				calls = append(calls, filepath.Base(scriptPath))
				<-ctx.Done()
				return nil, nil, nil
			},
		}
		d = CheckCustomHooks(Payload{ToolCall: ToolCall{Name: "run_command"}}, ToolArgs{}, expireOpts)
		assert.Equal(t, DecisionDeny, d.Decision)
		assert.Contains(t, d.Reason, "timed out")
		assert.Equal(t, []string{"01-first.sh"}, calls)
	})
}

func TestExecCustomHook_ProcessGroupAndTimeout(t *testing.T) {
	t.Parallel()
	var stdout, stderr bytes.Buffer
	cmd := newCustomHookCmd(context.Background(), "/bin/true", []byte("{}"), &stdout, &stderr)
	require.NotNil(t, cmd.SysProcAttr)
	assert.True(t, cmd.SysProcAttr.Setpgid)
	assert.Equal(t, customHookWaitDelay, cmd.WaitDelay)
	require.NotNil(t, cmd.Cancel)

	assert.NoError(t, killCustomHookProcessGroupWith(nil, syscall.Kill, (*os.Process).Kill))
	assert.NoError(t, killCustomHookProcessGroupWith(&exec.Cmd{}, syscall.Kill, (*os.Process).Kill))
	var sigPID int
	var sigSent syscall.Signal
	var procKilled bool
	mockCmd := &exec.Cmd{Process: &os.Process{Pid: 4242}}
	err := killCustomHookProcessGroupWith(mockCmd, func(pid int, sig syscall.Signal) error {
		sigPID, sigSent = pid, sig
		return syscall.ESRCH
	}, func(*os.Process) error {
		procKilled = true
		return os.ErrProcessDone
	})
	assert.NoError(t, err)
	assert.Equal(t, -4242, sigPID)
	assert.Equal(t, syscall.SIGKILL, sigSent)
	assert.True(t, procKilled)

	dir := t.TempDir()
	fastScript := filepath.Join(dir, "01-fast.sh")
	require.NoError(t, os.WriteFile(fastScript, []byte("#!/bin/sh\nprintf '{\"decision\":\"allow\"}'\n"), 0o755))
	out, errOut, runErr := execCustomHook(context.Background(), fastScript, []byte("{}"))
	require.NoError(t, runErr)
	assert.Equal(t, `{"decision":"allow"}`, string(out))
	assert.Empty(t, errOut)

	hangScript := filepath.Join(dir, "02-hang-child.sh")
	require.NoError(t, os.WriteFile(hangScript, []byte("#!/bin/sh\nsleep 10 & wait\n"), 0o755))
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, _, runErr = execCustomHook(ctx, hangScript, []byte("{}"))
	elapsed := time.Since(start)
	assert.ErrorIs(t, runErr, context.DeadlineExceeded)
	assert.Less(t, elapsed, 2*time.Second, "timed-out script with child process must not block until child exits")
}
