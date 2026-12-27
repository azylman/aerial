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
	"time"

	"github.com/samber/oops"
)

// EnvCustomHooksDir overrides the directory scanned for executable user PreToolUse hook scripts.
const EnvCustomHooksDir = "AERIAL_CUSTOM_HOOKS_DIR"

// DefaultCustomHookTimeout bounds each user hook script so a hung script fails closed before
// the harness kills hook-guard (scripts/hooks/hooks.json uses a 5s command timeout).
const DefaultCustomHookTimeout = 3 * time.Second

// CustomHookRunner executes one custom hook script with canonical JSON on stdin.
type CustomHookRunner func(ctx context.Context, scriptPath string, input []byte) (stdout, stderr []byte, err error)

type customHookMCP struct {
	Server    string          `json:"server"`
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

type customHookInput struct {
	ToolCall       ToolCall       `json:"toolCall"`
	ConversationID string         `json:"conversationId,omitempty"`
	Cwd            string         `json:"cwd,omitempty"`
	Namespace      string         `json:"namespace,omitempty"`
	MCP            *customHookMCP `json:"mcp,omitempty"`
}

// GetCustomHooksDir returns the directory containing synced user PreToolUse hook scripts:
// AERIAL_CUSTOM_HOOKS_DIR when set, otherwise <HOME>/.gemini/config/hooks/custom.
func GetCustomHooksDir(getenv func(string) string) string {
	if getenv == nil {
		return ""
	}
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
	if call, isMCP := resolveMCPCall(payload.ToolCall.Name, payload.ToolCall.Args, args); isMCP {
		in.MCP = &customHookMCP{
			Server:    call.Server,
			Tool:      call.Tool,
			Arguments: call.Arguments,
		}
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

func execCustomHook(ctx context.Context, scriptPath string, input []byte) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, scriptPath)
	cmd.Stdin = bytes.NewReader(input)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return stdout.Bytes(), stderr.Bytes(), ctx.Err()
	}
	return stdout.Bytes(), stderr.Bytes(), err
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

	var mergedOverwrite map[string]any
	for _, script := range scripts {
		name := filepath.Base(script)
		input, err := buildCustomHookInput(payload, args)
		if err != nil {
			return &Decision{
				Decision: DecisionDeny,
				Reason:   fmt.Sprintf("custom hook %q input error: %v", name, err),
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		stdout, stderr, runErr := runner(ctx, script, input)
		if runErr == nil && ctx.Err() != nil {
			runErr = ctx.Err()
		}
		cancel()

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
