package evolve

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	defaultForbiddenTokens = []string{
		"pulse-chaos",
		"forge-chaos",
		"relay-chaos",
		"crucible-chaos",
		"dockyard-chaos",
		"ledgerline-chaos",
		"anvil-grader",
		"beacon-chaos",
		"sieve-chaos",
		"BUILD_EVENTS",
		"ForgeBuild",
		"spec-01-scheduler",
		"spec-02-dag-orchestrator",
		"spec-03-queue-coordinator",
		"spec-04-release-train",
		"spec-05-brownfield",
		"spec-06-feature-extension",
		"spec-07-go-service",
		"spec-08-coalesced-projections",
		"spec-09-work-queue",
		"QUEUE_EVENTS",
		"RELEASE_EVENTS",
		"ReleaseTrain",
		"ORDER_EVENTS",
		"LEDGER_EVENTS",
		"check_runs",
		"CARD_WAKEUPS",
		"status_cards",
		"SIEVE_JOBS",
	}
	scenarioIDPattern = regexp.MustCompile(`\b[BCDFGPQRW]\d{1,2}\b`)
	hunkHeaderPattern = regexp.MustCompile(`^@@ -\d+(?:,(\d+))? \+\d+(?:,(\d+))? @@`)
)

// DiffGuardConfig configures RRSI-style anti-leakage diff validation.
type DiffGuardConfig struct {
	SkillName       string
	ForbiddenTokens []string
	MaxAddedLines   int
}

// DiffViolation describes a single policy violation detected in a candidate skill diff.
type DiffViolation struct {
	Rule    string `json:"rule"`
	File    string `json:"file,omitempty"`
	Line    int    `json:"line,omitempty"`
	Message string `json:"message"`
}

// ValidateSkillDiff inspects a unified diff against skill path scope, spec-leakage tokens,
// scenario ID references, and optional added-line budgets.
func ValidateSkillDiff(diffText string, cfg DiffGuardConfig) []DiffViolation {
	if !isValidSkillName(cfg.SkillName) {
		return []DiffViolation{{
			Rule:    "invalid_skill_name",
			Message: fmt.Sprintf("invalid skill name %q", cfg.SkillName),
		}}
	}

	allowedPrefix := ".agents/skills/discord/" + cfg.SkillName + "/"
	forbidden := mergeForbiddenTokens(cfg.ForbiddenTokens)

	var (
		violations  []DiffViolation
		currentFile string
		addedLines  int
		oldRem      int
		newRem      int
	)

	lines := strings.Split(strings.TrimSuffix(diffText, "\n"), "\n")
	for idx, rawLine := range lines {
		lineNum := idx + 1
		line := strings.TrimSuffix(rawLine, "\r")

		if oldRem > 0 || newRem > 0 {
			switch {
			case strings.HasPrefix(line, "+"):
				newRem--
				addedLines++
				violations = append(violations, checkAddedLine(line[1:], currentFile, lineNum, forbidden)...)
				continue
			case strings.HasPrefix(line, "-"):
				oldRem--
				continue
			case strings.HasPrefix(line, " "), line == "":
				// Empty lines inside a hunk represent whitespace-stripped blank context lines.
				oldRem--
				newRem--
				continue
			case strings.HasPrefix(line, `\`):
				// "\ No newline at end of file" does not consume hunk line counts.
				continue
			default:
				violations = append(violations, DiffViolation{
					Rule:    "malformed_hunk",
					File:    currentFile,
					Line:    lineNum,
					Message: fmt.Sprintf("unexpected line in hunk with %d old / %d new lines remaining", oldRem, newRem),
				})
				oldRem, newRem = 0, 0
				// Fall through to inspect this line as a potential diff header.
			}
		}

		if o, n, ok := parseHunkHeader(line); ok {
			oldRem, newRem = o, n
			continue
		}

		if paths, ok := parseHeaderPaths(line); ok {
			violations = append(violations, validateHeaderPaths(paths, line, allowedPrefix, lineNum, &currentFile)...)
			continue
		}

		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			addedLines++
			violations = append(violations, checkAddedLine(line[1:], currentFile, lineNum, forbidden)...)
		}
	}

	if oldRem != 0 || newRem != 0 {
		violations = append(violations, DiffViolation{
			Rule:    "malformed_hunk",
			File:    currentFile,
			Message: fmt.Sprintf("hunk ended with %d old / %d new lines remaining", oldRem, newRem),
		})
	}

	if cfg.MaxAddedLines > 0 && addedLines > cfg.MaxAddedLines {
		violations = append(violations, DiffViolation{
			Rule:    "max_added_lines",
			Message: fmt.Sprintf("diff adds %d lines, exceeding limit of %d", addedLines, cfg.MaxAddedLines),
		})
	}

	return violations
}

func validateHeaderPaths(paths []string, line, allowedPrefix string, lineNum int, currentFile *string) []DiffViolation {
	if len(paths) == 0 {
		return []DiffViolation{{
			Rule:    "disallowed_path",
			Line:    lineNum,
			Message: fmt.Sprintf("unparseable diff header %q", line),
		}}
	}
	var violations []DiffViolation
	for _, p := range paths {
		if p == "/dev/null" {
			continue
		}
		*currentFile = p
		if !isAllowedSkillPath(p, allowedPrefix) {
			violations = append(violations, DiffViolation{
				Rule:    "disallowed_path",
				File:    p,
				Line:    lineNum,
				Message: fmt.Sprintf("path %q is outside %q", p, allowedPrefix),
			})
		}
	}
	return violations
}

func parseHunkHeader(line string) (oldCount, newCount int, ok bool) {
	m := hunkHeaderPattern.FindStringSubmatch(line)
	if m == nil {
		return 0, 0, false
	}
	oldCount = 1
	if m[1] != "" {
		v, err := strconv.Atoi(m[1])
		if err != nil {
			return 0, 0, false
		}
		oldCount = v
	}
	newCount = 1
	if m[2] != "" {
		v, err := strconv.Atoi(m[2])
		if err != nil {
			return 0, 0, false
		}
		newCount = v
	}
	return oldCount, newCount, true
}

func parseHeaderPaths(line string) ([]string, bool) {
	switch {
	case strings.HasPrefix(line, "diff --git "):
		rest := strings.TrimSpace(strings.TrimPrefix(line, "diff --git "))
		fields := strings.Fields(rest)
		if len(fields) != 2 || !strings.HasPrefix(fields[0], "a/") || !strings.HasPrefix(fields[1], "b/") {
			return nil, true
		}
		return []string{fields[0][2:], fields[1][2:]}, true
	case strings.HasPrefix(line, "rename from "):
		return []string{strings.TrimSpace(strings.TrimPrefix(line, "rename from "))}, true
	case strings.HasPrefix(line, "rename to "):
		return []string{strings.TrimSpace(strings.TrimPrefix(line, "rename to "))}, true
	case strings.HasPrefix(line, "copy from "):
		return []string{strings.TrimSpace(strings.TrimPrefix(line, "copy from "))}, true
	case strings.HasPrefix(line, "copy to "):
		return []string{strings.TrimSpace(strings.TrimPrefix(line, "copy to "))}, true
	case strings.HasPrefix(line, "+++ "), strings.HasPrefix(line, "--- "):
		raw := strings.TrimSpace(line[4:])
		if tab := strings.IndexByte(raw, '\t'); tab >= 0 {
			raw = raw[:tab]
		}
		if raw == "/dev/null" {
			return []string{raw}, true
		}
		if strings.HasPrefix(raw, "a/") || strings.HasPrefix(raw, "b/") {
			raw = raw[2:]
		}
		return []string{raw}, true
	default:
		return nil, false
	}
}

func checkAddedLine(content, currentFile string, lineNum int, forbidden []string) []DiffViolation {
	var violations []DiffViolation
	lowerContent := strings.ToLower(content)
	for _, tok := range forbidden {
		if tok == "" {
			continue
		}
		if strings.Contains(lowerContent, strings.ToLower(tok)) {
			violations = append(violations, DiffViolation{
				Rule:    "forbidden_token",
				File:    currentFile,
				Line:    lineNum,
				Message: fmt.Sprintf("added line contains forbidden token %q", tok),
			})
		}
	}
	if match := scenarioIDPattern.FindString(content); match != "" {
		violations = append(violations, DiffViolation{
			Rule:    "scenario_id_leak",
			File:    currentFile,
			Line:    lineNum,
			Message: fmt.Sprintf("added line references scenario ID %q", match),
		})
	}
	return violations
}

func mergeForbiddenTokens(extra []string) []string {
	seen := make(map[string]struct{}, len(defaultForbiddenTokens)+len(extra))
	out := make([]string, 0, len(defaultForbiddenTokens)+len(extra))
	for _, tok := range defaultForbiddenTokens {
		lower := strings.ToLower(tok)
		seen[lower] = struct{}{}
		out = append(out, tok)
	}
	for _, tok := range extra {
		trimmed := strings.TrimSpace(tok)
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		if _, exists := seen[lower]; exists {
			continue
		}
		seen[lower] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

func isValidSkillName(name string) bool {
	if strings.TrimSpace(name) == "" {
		return false
	}
	if strings.Contains(name, "/") || strings.Contains(name, "\\") || strings.Contains(name, "..") {
		return false
	}
	return true
}

func isAllowedSkillPath(p, allowedPrefix string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") {
		return false
	}
	if slices.Contains(strings.Split(p, "/"), "..") {
		return false
	}
	cleaned := path.Clean(p)
	return strings.HasPrefix(cleaned, allowedPrefix) && len(cleaned) > len(allowedPrefix)
}
