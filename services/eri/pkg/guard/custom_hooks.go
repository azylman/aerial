package guard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/samber/oops"
)

// EnvCustomHooksDir overrides the directory scanned for executable user PreToolUse hook scripts.
const EnvCustomHooksDir = "AERIAL_CUSTOM_HOOKS_DIR"

// DefaultCustomHookTimeout bounds the entire custom hook chain so hung or cumulatively slow
// scripts fail closed before the harness kills hook-guard (scripts/hooks/hooks.json uses a 5s
// command timeout).
const DefaultCustomHookTimeout = 3 * time.Second

// customHookWaitDelay bounds pipe draining after a timed-out script's process group is killed.
const customHookWaitDelay = 200 * time.Millisecond

// CustomHookRunner executes one custom hook script with canonical JSON on stdin.
type CustomHookRunner func(ctx context.Context, scriptPath string, input []byte) (stdout, stderr []byte, err error)

type customHookMCP struct {
	Server    string          `json:"server"`
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

type customHookInput struct {
	ToolCall       ToolCall        `json:"toolCall"`
	ConversationID string          `json:"conversationId,omitempty"`
	Cwd            string          `json:"cwd,omitempty"`
	Namespace      string          `json:"namespace,omitempty"`
	MCP            *customHookMCP  `json:"mcp,omitempty"`
	MCPCalls       []customHookMCP `json:"mcpCalls,omitempty"`
}

// GetCustomHooksDir returns the directory containing synced user PreToolUse hook scripts:
// AERIAL_CUSTOM_HOOKS_DIR when set, otherwise <HOME>/.gemini/config/hooks/custom.
func GetCustomHooksDir(getenv func(string) string) string {
	if dir := strings.TrimSpace(getenv(EnvCustomHooksDir)); dir != "" {
		return dir
	}
	if home := strings.TrimSpace(getenv("HOME")); home != "" {
		return filepath.Join(home, ".gemini", "config", "hooks", "custom")
	}
	return ""
}

// listCustomHooks returns sorted paths to executable non-hidden files in dir, skipping hooks.json.
func listCustomHooks(dir string) []string {
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var scripts []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || name == "hooks.json" {
			continue
		}
		full := filepath.Join(dir, name)
		fi, sErr := os.Stat(full)
		if sErr != nil || fi.IsDir() || fi.Mode().Perm()&0o111 == 0 {
			continue
		}
		scripts = append(scripts, full)
	}
	return scripts
}

func buildCustomHookInput(payload Payload, args ToolArgs) ([]byte, error) {
	in := customHookInput{
		ToolCall:       payload.ToolCall,
		ConversationID: payload.ConversationID,
		Cwd:            args.Cwd,
		Namespace:      args.Namespace,
	}
	if strings.EqualFold(strings.TrimSpace(payload.ToolCall.Name), toolExec) && args.Namespace == "" {
		for _, call := range codexExecMCPCalls(payload.ToolCall.Args, args) {
			in.MCPCalls = append(in.MCPCalls, customHookMCP(call))
		}
	} else if call, isMCP := resolveMCPCall(payload.ToolCall.Name, payload.ToolCall.Args, args); isMCP {
		mc := customHookMCP(call)
		in.MCP = &mc
		in.MCPCalls = []customHookMCP{mc}
	}
	data, err := json.Marshal(in)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "marshal custom hook input")
	}
	return data, nil
}

func parseCustomHookResult(name string, stdout, stderr []byte, err error) *Decision {
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return &Decision{
				Decision: DecisionDeny,
				Reason:   fmt.Sprintf("custom hook %q timed out", name),
			}
		}
		if reason := strings.TrimSpace(string(stderr)); reason != "" {
			return &Decision{Decision: DecisionDeny, Reason: reason}
		}
		return &Decision{
			Decision: DecisionDeny,
			Reason:   fmt.Sprintf("custom hook %q failed: %v", name, err),
		}
	}

	trimmed := bytes.TrimSpace(stdout)
	if len(trimmed) == 0 {
		return &Decision{Decision: DecisionAllow}
	}

	var d Decision
	if uErr := json.Unmarshal(trimmed, &d); uErr != nil {
		return &Decision{
			Decision: DecisionDeny,
			Reason:   fmt.Sprintf("custom hook %q returned invalid JSON", name),
		}
	}
	switch d.Decision {
	case "", DecisionAllow:
		d.Decision = DecisionAllow
		return &d
	case DecisionDeny:
		if strings.TrimSpace(d.Reason) == "" {
			d.Reason = fmt.Sprintf("denied by custom hook %q", name)
		}
		return &d
	default:
		return &Decision{
			Decision: DecisionDeny,
			Reason:   fmt.Sprintf("custom hook %q returned unknown decision %q", name, d.Decision),
		}
	}
}

func killCustomHookProcessGroupWith(cmd *exec.Cmd, signalFunc func(int, syscall.Signal) error, killFunc func(*os.Process) error) error {
	sigErr := signalFunc(-cmd.Process.Pid, syscall.SIGKILL)
	if errors.Is(sigErr, os.ErrProcessDone) || errors.Is(sigErr, syscall.ESRCH) {
		sigErr = nil
	}
	killErr := killFunc(cmd.Process)
	if errors.Is(killErr, os.ErrProcessDone) || errors.Is(killErr, syscall.ESRCH) {
		killErr = nil
	}
	return errors.Join(sigErr, killErr)
}

func newCustomHookCmd(
	ctx context.Context,
	scriptPath string,
	input []byte,
	stdout, stderr *bytes.Buffer,
	signalFunc func(int, syscall.Signal) error,
	killFunc func(*os.Process) error,
) *exec.Cmd {
	cmd := exec.CommandContext(ctx, scriptPath)
	cmd.Stdin = bytes.NewReader(input)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = customHookWaitDelay
	cmd.Cancel = func() error {
		return killCustomHookProcessGroupWith(cmd, signalFunc, killFunc)
	}
	return cmd
}

func execCustomHookWith(ctx context.Context, scriptPath string, input []byte, run func(*exec.Cmd) error) ([]byte, []byte, error) {
	var stdout, stderr bytes.Buffer
	cmd := newCustomHookCmd(ctx, scriptPath, input, &stdout, &stderr, syscall.Kill, (*os.Process).Kill)
	err := run(cmd)
	if ctx.Err() != nil {
		return stdout.Bytes(), stderr.Bytes(), ctx.Err()
	}
	return stdout.Bytes(), stderr.Bytes(), err
}

func execCustomHook(ctx context.Context, scriptPath string, input []byte) ([]byte, []byte, error) {
	return execCustomHookWith(ctx, scriptPath, input, (*exec.Cmd).Run)
}

func applyOverwriteToCustomInput(payload *Payload, args *ToolArgs, overwrite map[string]any) {
	if len(overwrite) == 0 {
		return
	}
	if cmd, ok := overwrite[argCommandLine].(string); ok {
		args.CommandLine = cmd
	}
	var toolArgs map[string]any
	if len(payload.ToolCall.Args) > 0 {
		if err := json.Unmarshal(payload.ToolCall.Args, &toolArgs); err != nil {
			toolArgs = nil
		}
	}
	if toolArgs == nil {
		toolArgs = make(map[string]any, len(overwrite))
	}
	maps.Copy(toolArgs, overwrite)
	if updated, err := json.Marshal(toolArgs); err == nil {
		payload.ToolCall.Args = updated
	}
}

// CheckCustomHooks executes every executable hook script in opts.CustomHooksDir in sorted
// filename order. Scripts receive a normalized JSON payload on stdin across all engines and
// fail closed on deny decisions, non-zero exits, timeouts, or malformed output.
func CheckCustomHooks(payload Payload, args ToolArgs, opts Options) *Decision {
	scripts := listCustomHooks(opts.CustomHooksDir)
	if len(scripts) == 0 {
		return &Decision{Decision: DecisionAllow}
	}
	runner := opts.CustomHookRunner
	if runner == nil {
		runner = execCustomHook
	}
	timeout := opts.CustomHookTimeout
	if timeout <= 0 {
		timeout = DefaultCustomHookTimeout
	}
	chainCtx, chainCancel := context.WithTimeout(context.Background(), timeout)
	defer chainCancel()

	var mergedOverwrite map[string]any
	for _, script := range scripts {
		name := filepath.Base(script)
		if chainCtx.Err() != nil {
			return parseCustomHookResult(name, nil, nil, chainCtx.Err())
		}
		input, err := buildCustomHookInput(payload, args)
		if err != nil {
			return &Decision{
				Decision: DecisionDeny,
				Reason:   fmt.Sprintf("custom hook %q input error: %v", name, err),
			}
		}
		stdout, stderr, runErr := runner(chainCtx, script, input)
		if runErr == nil && chainCtx.Err() != nil {
			runErr = chainCtx.Err()
		}

		d := parseCustomHookResult(name, stdout, stderr, runErr)
		if d.Decision == DecisionDeny {
			return d
		}
		if len(d.Overwrite) > 0 {
			if mergedOverwrite == nil {
				mergedOverwrite = make(map[string]any, len(d.Overwrite))
			}
			maps.Copy(mergedOverwrite, d.Overwrite)
			applyOverwriteToCustomInput(&payload, &args, d.Overwrite)
		}
	}
	return &Decision{Decision: DecisionAllow, Overwrite: mergedOverwrite}
}
