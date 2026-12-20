package guard

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// MaxSyncWaitMs is the maximum synchronous wait duration (10s) supported by Antigravity's run_command tool.
const MaxSyncWaitMs = 10000

// ScheduleDenyReason explains the CLI schedule tool prohibition and points to persistent scheduler MCP tools.
const ScheduleDenyReason = "The built-in ephemeral CLI 'schedule' tool is strictly prohibited by system invariants " +
	"because it is ephemeral in-memory state lost across restarts. ALWAYS use persistent haro scheduler MCP tools instead: " +
	"schedule_recurring (set silent=true for silent periodic checks), schedule_once, watch_event, update_cron_schedule, update_event_watch, list_schedules, get_schedule, cancel_schedule."

// SleepDenyReason explains the foreground sleep prohibition in run_command.
const SleepDenyReason = "Arbitrary sleep/polling commands in run_command are prohibited by system invariants. " +
	"When a background task or subagent is running and no parallel work remains, stop calling tools and wait for the " +
	"<SYSTEM_MESSAGE> completion wakeup before running any dependent follow-up or PR submission steps."

// TaskPollDenyReason explains the background task polling prohibition.
const TaskPollDenyReason = "Manual background task polling ('manage_task status'/'list' or reading '/.system_generated/tasks/' logs) " +
	"is strictly prohibited by the Zero-Polling Policy. When a background task or subagent is running and no parallel work remains, " +
	"stop calling tools and wait for the <SYSTEM_MESSAGE> completion wakeup before running any dependent follow-up or PR submission steps."

// SubagentPollDenyReason explains the subagent status polling prohibition.
const SubagentPollDenyReason = "Manual subagent status polling ('manage_subagents list') is strictly prohibited by the Zero-Polling Policy. " +
	"When a background task or subagent is running and no parallel work remains, stop calling tools and wait for the " +
	"<SYSTEM_MESSAGE> completion wakeup before running any dependent follow-up or PR submission steps."

// sleepCommandPattern matches executable sleep invocations with duration >= 1 second like `sleep 1`, `sleep 3`, `/bin/sleep 5`, `foo && sleep 20`.
var sleepCommandPattern = regexp.MustCompile(`(?:^|[;&|\n]\s*)(?:/bin/|/usr/bin/)?sleep\s+([1-9]\d*)(?:s|m)?(?:\s|$|[;&|])`)

// whileSleepPattern matches while loops executing sleep commands.
var whileSleepPattern = regexp.MustCompile(`while\s+.*?(?:do|;)\s*(?:/bin/|/usr/bin/)?sleep\s+`)

// pythonSingleQuotePattern matches single-quoted `python -c '...'` or `python3 -c '...'` invocations.
var pythonSingleQuotePattern = regexp.MustCompile(`(?:^|[;&|\n]\s*)(?:/usr/bin/|/usr/local/bin/|/bin/)?python[0-9.]*\s+-c\s+'`)

// CheckSchedule evaluates tool calls against scheduling, sleep, polling, and synchronous wait invariants.
func CheckSchedule(payload Payload, args ToolArgs) *Decision {
	switch normalizeToolName(payload.ToolCall.Name) {
	case "schedule":
		return &Decision{Decision: DecisionDeny, Reason: ScheduleDenyReason}
	case "manage_task":
		if act := args.NormalizedAction(); act == "status" || act == "list" {
			return &Decision{Decision: DecisionDeny, Reason: TaskPollDenyReason}
		}
	case "manage_subagents":
		if args.NormalizedAction() == "list" {
			return &Decision{Decision: DecisionDeny, Reason: SubagentPollDenyReason}
		}
	case toolViewFile, toolReadFile, toolRead:
		if isTaskLogPath(args.FilePath()) {
			return &Decision{Decision: DecisionDeny, Reason: TaskPollDenyReason}
		}
	case toolRunCommand, toolBash:
		return checkScheduleRunCommand(args, payload.IsClaude())
	}
	return &Decision{Decision: DecisionAllow}
}

func checkScheduleRunCommand(args ToolArgs, isClaude bool) *Decision {
	if isSleepCommand(args.CommandLine) {
		return &Decision{Decision: DecisionDeny, Reason: SleepDenyReason}
	}
	if isTaskLogPath(args.CommandLine) {
		return &Decision{Decision: DecisionDeny, Reason: TaskPollDenyReason}
	}

	var overwrite map[string]any
	rewritten, hasSSH := rewriteSSHCommand(stripGoTestVerbose(rewritePythonInlineQuotes(args.CommandLine)))
	if rewritten != args.CommandLine {
		overwrite = map[string]any{argCommandLine: rewritten}
	}
	if !isClaude && !args.IsDaemonBool() {
		overwrite = applyRunCommandDefaults(overwrite, args, hasSSH)
	}
	return &Decision{Decision: DecisionAllow, Overwrite: overwrite}
}

func applyRunCommandDefaults(overwrite map[string]any, args ToolArgs, hasSSH bool) map[string]any {
	ensure := func() map[string]any {
		if overwrite == nil {
			overwrite = make(map[string]any)
		}
		return overwrite
	}
	if args.WaitMs() != MaxSyncWaitMs {
		ensure()["WaitMsBeforeAsync"] = MaxSyncWaitMs
	}
	if args.NotificationTimeoutSec() <= 0 {
		timeoutSec := DefaultNotifyTimeoutSec
		if hasSSH {
			timeoutSec = SSHNotifyTimeoutSec
		}
		ensure()["NotificationTimeoutSeconds"] = timeoutSec
	}
	return overwrite
}

func rewritePythonInlineQuotes(cmd string) string {
	if !strings.Contains(cmd, "python") || !strings.Contains(cmd, "-c") || !strings.Contains(cmd, `\"`) {
		return cmd
	}
	locs := pythonSingleQuotePattern.FindAllStringIndex(cmd, -1)
	if len(locs) == 0 {
		return cmd
	}

	rewritten := cmd
	for _, loc := range slices.Backward(locs) {
		start := loc[1]
		end := findClosingSingleQuote(rewritten, start)
		if end > start {
			fixedBody := unescapeBracedQuotes(rewritten[start:end])
			rewritten = rewritten[:start] + fixedBody + rewritten[end:]
		}
	}
	return rewritten
}

func findClosingSingleQuote(s string, start int) int {
	for i := start; i < len(s); i++ {
		if s[i] == '\'' {
			if strings.HasPrefix(s[i:], `'\''`) {
				i += 3
				continue
			}
			return i
		}
	}
	return -1
}

func unescapeBracedQuotes(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if qTok := quoteTokenAt(s, i, false); qTok != "" {
			if isFStringPrefix(s, i) {
				i = scanFString(s, i, qTok, &b)
			} else {
				i = copyQuotedString(s, i, qTok, &b)
			}
			continue
		}
		if s[i] == '\\' && i+1 < len(s) {
			b.WriteByte('\\')
			i++
			b.WriteByte(s[i])
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// scanFString scans a Python f-string literal and unescapes \" only inside {...} interpolation expressions.
func scanFString(s string, start int, closeTok string, b *strings.Builder) int {
	outQuote := closeTok
	if closeTok == `\"` {
		outQuote = `"`
	}
	b.WriteString(outQuote)
	depth := 0
	for i := start + len(closeTok); i < len(s); i++ {
		if depth == 0 && strings.HasPrefix(s[i:], closeTok) {
			b.WriteString(outQuote)
			return i + len(closeTok) - 1
		}
		if depth > 0 {
			if qTok := quoteTokenAt(s, i, true); qTok != "" {
				if isFStringPrefix(s, i) {
					i = scanFString(s, i, qTok, b)
				} else {
					i = copyQuotedString(s, i, qTok, b)
				}
				continue
			}
		}
		if s[i] == '\\' && i+1 < len(s) {
			b.WriteByte('\\')
			i++
			b.WriteByte(s[i])
			continue
		}
		switch s[i] {
		case '{':
			if depth == 0 && i+1 < len(s) && s[i+1] == '{' {
				b.WriteString("{{")
				i++
				continue
			}
			depth++
			b.WriteByte('{')
		case '}':
			if depth > 0 {
				depth--
			}
			b.WriteByte('}')
		default:
			b.WriteByte(s[i])
		}
	}
	return len(s) - 1
}

func copyQuotedString(s string, start int, closeTok string, b *strings.Builder) int {
	outQuote := closeTok
	if closeTok == `\"` {
		outQuote = `"`
	}
	b.WriteString(outQuote)
	for i := start + len(closeTok); i < len(s); i++ {
		if strings.HasPrefix(s[i:], closeTok) {
			b.WriteString(outQuote)
			return i + len(closeTok) - 1
		}
		if s[i] == '\\' && i+1 < len(s) {
			b.WriteByte('\\')
			i++
			b.WriteByte(s[i])
			continue
		}
		b.WriteByte(s[i])
	}
	return len(s) - 1
}

func quoteTokenAt(s string, i int, allowEscapedDouble bool) string {
	if allowEscapedDouble && strings.HasPrefix(s[i:], `\"`) {
		return `\"`
	}
	if s[i] == '"' {
		return `"`
	}
	if strings.HasPrefix(s[i:], `'\''`) {
		return `'\''`
	}
	return ""
}

func isFStringPrefix(s string, quoteIdx int) bool {
	if quoteIdx >= 2 && isFAndR(s[quoteIdx-2], s[quoteIdx-1]) {
		return quoteIdx == 2 || !isIdentChar(s[quoteIdx-3])
	}
	if quoteIdx >= 1 && (s[quoteIdx-1]|0x20) == 'f' {
		return quoteIdx == 1 || !isIdentChar(s[quoteIdx-2])
	}
	return false
}

func isFAndR(a, b byte) bool {
	al, bl := a|0x20, b|0x20
	return (al == 'f' && bl == 'r') || (al == 'r' && bl == 'f')
}

func isIdentChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

func isTaskLogPath(s string) bool {
	return strings.Contains(filepath.ToSlash(s), "/.system_generated/tasks/")
}

func isSleepCommand(cmd string) bool {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return false
	}
	return sleepCommandPattern.MatchString(cmd) || whileSleepPattern.MatchString(cmd)
}
