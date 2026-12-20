package guard

import (
	"path/filepath"
	"slices"
	"strings"
)

const (
	// DefaultNotifyTimeoutSec is the default NotificationTimeoutSeconds for non-daemon, non-SSH run_command calls.
	DefaultNotifyTimeoutSec = 120
	// SSHNotifyTimeoutSec is the default NotificationTimeoutSeconds for non-daemon run_command calls invoking ssh.
	SSHNotifyTimeoutSec = 60
)

// sshArgFlagChars lists OpenSSH short option letters that consume an argument (attached or next token).
const sshArgFlagChars = "BbcDEeFIiJLlmOopQRSWw"

type sshSegment struct {
	text     string
	offset   int
	fromPipe bool
}

type sshParsedArgs struct {
	hasNoStdin     bool
	hasTTY         bool
	hasStdinNull   bool
	hasNoRemoteCmd bool
	destIdx        int
	cmdStartIdx    int
}

// rewriteSSHCommand injects `-n` on non-piped remote ssh invocations lacking `-n`/`-t`/`-tt`/`StdinNull`
// and injects `-InputFormat None` on non-piped remote PowerShell invocations lacking `-InputFormat`.
// It never wraps ssh in a hard `timeout` command. The returned bool reports whether cmd invokes ssh.
func rewriteSSHCommand(cmd string) (string, bool) {
	if !strings.Contains(cmd, "ssh") {
		return cmd, false
	}

	var spans []byteSpan
	hasSSH := false
	for _, seg := range splitSSHSegments(cmd) {
		tokens := tokenizeWithOffsets(seg.text, seg.offset)
		sshIdx := skipEnvTokens(tokens)
		if sshIdx >= len(tokens) {
			continue
		}
		if filepath.Base(strings.TrimLeft(tokens[sshIdx].value, "(")) != "ssh" {
			continue
		}
		hasSSH = true
		if seg.fromPipe || hasUnquotedStdinRedirect(seg.text) {
			continue
		}

		parsed := parseSSHArgs(tokens, sshIdx)
		if parsed.destIdx < 0 || parsed.hasNoRemoteCmd || !hasRemoteCommandArg(tokens, parsed.cmdStartIdx) {
			continue
		}

		if !parsed.hasNoStdin && !parsed.hasTTY && !parsed.hasStdinNull {
			pos := tokens[sshIdx].endOffset
			spans = append(spans, byteSpan{start: pos, end: pos, repl: " -n"})
		}
		spans = append(spans, collectPowerShellSpans(cmd, tokens, parsed.cmdStartIdx)...)
	}

	if len(spans) == 0 {
		return cmd, hasSSH
	}
	rewritten := cmd
	for _, sp := range slices.Backward(spans) {
		rewritten = rewritten[:sp.start] + sp.repl + rewritten[sp.end:]
	}
	return rewritten, hasSSH
}

// splitSSHSegments splits cmd on shell delimiters (;, &&, ||, |, |&, \n) while respecting quotes,
// backslash escapes, and unquoted `#` comments. Each segment records whether it receives piped stdin.
func splitSSHSegments(cmd string) []sshSegment {
	var segs []sshSegment
	inSingle, inDouble, escaped := false, false, false
	start := 0
	prevPipe := false

	flush := func(end int, delim string) {
		raw := cmd[start:end]
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			segs = append(segs, sshSegment{
				text:     trimmed,
				offset:   start + strings.Index(raw, trimmed),
				fromPipe: prevPipe,
			})
			prevPipe = delim == "|" || delim == "|&"
			return
		}
		switch delim {
		case "|", "|&":
			prevPipe = true
		case ";", "&&", "||":
			prevPipe = false
		}
	}

	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' && !inSingle {
			escaped = true
			continue
		}
		switch {
		case ch == '\'' && !inDouble:
			inSingle = !inSingle
		case ch == '"' && !inSingle:
			inDouble = !inDouble
		case !inSingle && !inDouble:
			if ch == '#' && isCommentStart(cmd, i) {
				flush(i, "")
				i = skipToLineEnd(cmd, i)
				start = min(i+1, len(cmd))
				continue
			}
			if delim, width := sshDelimiterAt(cmd, i); width > 0 {
				flush(i, delim)
				i += width - 1
				start = i + 1
			}
		}
	}
	flush(len(cmd), "")
	return segs
}

func skipToLineEnd(s string, i int) int {
	for i < len(s) && s[i] != '\n' {
		i++
	}
	return i
}

func isCommentStart(s string, i int) bool {
	if i == 0 {
		return true
	}
	switch s[i-1] {
	case ' ', '\t', '\n', '\r', ';', '&', '|', '(':
		return true
	default:
		return false
	}
}

func sshDelimiterAt(cmd string, i int) (string, int) {
	ch := cmd[i]
	if ch == '|' && i+1 < len(cmd) && cmd[i+1] == '&' {
		return "|&", 2
	}
	if width := delimiterWidth(cmd, i); width > 0 {
		return cmd[i : i+width], width
	}
	return "", 0
}

func hasUnquotedStdinRedirect(seg string) bool {
	inSingle, inDouble, escaped := false, false, false
	for i := range len(seg) {
		ch := seg[i]
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' && !inSingle {
			escaped = true
			continue
		}
		switch {
		case ch == '\'' && !inDouble:
			inSingle = !inSingle
		case ch == '"' && !inSingle:
			inDouble = !inDouble
		case !inSingle && !inDouble && ch == '<':
			return true
		}
	}
	return false
}

func parseSSHArgs(tokens []locatedToken, sshIdx int) sshParsedArgs {
	parsed := sshParsedArgs{destIdx: -1, cmdStartIdx: len(tokens)}
	for i := sshIdx + 1; i < len(tokens); i++ {
		tok := tokens[i].value
		if tok == "--" {
			if i+1 < len(tokens) {
				parsed.destIdx = i + 1
				parsed.cmdStartIdx = i + 2
			}
			return parsed
		}
		if !strings.HasPrefix(tok, "-") || tok == "-" {
			parsed.destIdx = i
			parsed.cmdStartIdx = i + 1
			return parsed
		}
		i = parseSSHFlagCluster(&parsed, tok[1:], tokens, i)
	}
	return parsed
}

func parseSSHFlagCluster(parsed *sshParsedArgs, flags string, tokens []locatedToken, idx int) int {
	for j := range len(flags) {
		ch := flags[j]
		switch ch {
		case 'n':
			parsed.hasNoStdin = true
		case 't':
			parsed.hasTTY = true
		case 'N':
			parsed.hasNoRemoteCmd = true
		}
		if !strings.ContainsRune(sshArgFlagChars, rune(ch)) {
			continue
		}
		val := ""
		if j+1 < len(flags) {
			val = flags[j+1:]
		} else if idx+1 < len(tokens) {
			idx++
			val = tokens[idx].value
		}
		if ch == 'o' && isStdinNullOption(val) {
			parsed.hasStdinNull = true
		}
		return idx
	}
	return idx
}

func isStdinNullOption(opt string) bool {
	trimmed := strings.TrimSpace(opt)
	key, _, hasEq := strings.Cut(trimmed, "=")
	if !hasEq {
		fields := strings.Fields(trimmed)
		if len(fields) == 0 {
			return false
		}
		key = fields[0]
	}
	return strings.EqualFold(strings.TrimSpace(key), "stdinnull")
}

func hasRemoteCommandArg(tokens []locatedToken, cmdStartIdx int) bool {
	for i := cmdStartIdx; i < len(tokens); i++ {
		v := strings.TrimSpace(tokens[i].value)
		if v == "" || v == "&" {
			continue
		}
		if isStandaloneRedirectOp(v) {
			i++
			continue
		}
		if isRedirectionOnlyToken(v) {
			continue
		}
		return true
	}
	return false
}

func isStandaloneRedirectOp(tok string) bool {
	switch tok {
	case ">", ">>", "1>", "1>>", "2>", "2>>", "&>", "&>>":
		return true
	default:
		return false
	}
}

func isRedirectionOnlyToken(tok string) bool {
	return strings.HasPrefix(tok, ">") || strings.HasPrefix(tok, "1>") || strings.HasPrefix(tok, "2>") || strings.HasPrefix(tok, "&>")
}

func collectPowerShellSpans(cmd string, tokens []locatedToken, cmdStartIdx int) []byteSpan {
	if cmdStartIdx >= len(tokens) {
		return nil
	}
	// Single quoted remote command string (e.g. ssh host "powershell -NoProfile -Command ...").
	if cmdStartIdx == len(tokens)-1 {
		tok := tokens[cmdStartIdx]
		raw := cmd[tok.startOffset:tok.endOffset]
		if len(raw) >= 2 && (raw[0] == '\'' || raw[0] == '"') && raw[len(raw)-1] == raw[0] {
			inner := raw[1 : len(raw)-1]
			return collectPowerShellInRemoteString(inner, tok.startOffset+1)
		}
	}
	return collectPowerShellInTokens(tokens[cmdStartIdx:])
}

func collectPowerShellInRemoteString(inner string, baseOffset int) []byteSpan {
	var spans []byteSpan
	for _, seg := range splitSSHSegments(inner) {
		if seg.fromPipe || hasUnquotedStdinRedirect(seg.text) {
			continue
		}
		tokens := tokenizeRemoteWithOffsets(seg.text, baseOffset+seg.offset)
		spans = append(spans, collectPowerShellInTokens(tokens)...)
	}
	return spans
}

// tokenizeRemoteWithOffsets scans a remote command string into tokens using POSIX double-quote
// escaping (only ", \, $, `, and newline are escaped by \) so Windows paths keep backslashes.
func tokenizeRemoteWithOffsets(sub string, baseOffset int) []locatedToken {
	var tokens []locatedToken
	for i := 0; i < len(sub); {
		for i < len(sub) && isRemoteSpace(sub[i]) {
			i++
		}
		if i >= len(sub) {
			break
		}
		val, end := scanRemoteToken(sub, i)
		tokens = append(tokens, locatedToken{value: val, startOffset: baseOffset + i, endOffset: baseOffset + end})
		i = end
	}
	return tokens
}

func isRemoteSpace(ch byte) bool {
	return ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r'
}

func scanRemoteToken(sub string, start int) (string, int) {
	var b strings.Builder
	var quote byte
	i := start
	for i < len(sub) {
		ch := sub[i]
		if quote == 0 && isRemoteSpace(ch) {
			break
		}
		if quote == '\'' {
			if ch == '\'' {
				quote = 0
			} else {
				b.WriteByte(ch)
			}
			i++
			continue
		}
		if ch == '\\' && i+1 < len(sub) && (quote == 0 || isDoubleQuoteEscapable(sub[i+1])) {
			b.WriteByte(sub[i+1])
			i += 2
			continue
		}
		if ch == '\'' || ch == '"' {
			switch quote {
			case 0:
				quote = ch
			case ch:
				quote = 0
			default:
				b.WriteByte(ch)
			}
			i++
			continue
		}
		b.WriteByte(ch)
		i++
	}
	return b.String(), i
}

func isDoubleQuoteEscapable(ch byte) bool {
	return ch == '"' || ch == '\\' || ch == '$' || ch == '`' || ch == '\n'
}

func collectPowerShellInTokens(tokens []locatedToken) []byteSpan {
	idx := skipEnvTokens(tokens)
	if idx >= len(tokens) || !isPowerShellBinary(tokens[idx].value) {
		return nil
	}
	if hasInputFormatFlag(tokens[idx+1:]) {
		return nil
	}
	pos := tokens[idx].endOffset
	return []byteSpan{{start: pos, end: pos, repl: " -InputFormat None"}}
}

func isPowerShellBinary(tok string) bool {
	base := tok
	if i := strings.LastIndexAny(base, `/\`); i >= 0 {
		base = base[i+1:]
	}
	switch strings.ToLower(base) {
	case "powershell", "powershell.exe", "pwsh", "pwsh.exe":
		return true
	default:
		return false
	}
}

func hasInputFormatFlag(tokens []locatedToken) bool {
	for _, tok := range tokens {
		lower := strings.ToLower(tok.value)
		if lower == "-inputformat" || strings.HasPrefix(lower, "-inputformat:") || strings.HasPrefix(lower, "-inputformat=") {
			return true
		}
	}
	return false
}
