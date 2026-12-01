package evolve

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

var (
	defaultForbiddenTokens = []string{
		"pulse-chaos",
		"forge-chaos",
		"crucible-chaos",
		"BUILD_EVENTS",
		"ForgeBuild",
	}
	scenarioIDPattern = regexp.MustCompile(`\b[CD]\d{1,2}\b`)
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
	)

	lines := strings.Split(diffText, "\n")
	for idx, rawLine := range lines {
		lineNum := idx + 1
		line := strings.TrimSuffix(rawLine, "\r")

		if headerPath, ok := parseUnifiedHeaderPath(line); ok {
			if headerPath != "/dev/null" {
				currentFile = headerPath
				if !isAllowedSkillPath(headerPath, allowedPrefix) {
					violations = append(violations, DiffViolation{
						Rule:    "disallowed_path",
						File:    headerPath,
						Line:    lineNum,
						Message: fmt.Sprintf("path %q is outside %q", headerPath, allowedPrefix),
					})
				}
			}
			continue
		}

		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			addedLines++
			violations = append(violations, checkAddedLine(line[1:], currentFile, lineNum, forbidden)...)
		}
	}

	if cfg.MaxAddedLines > 0 && addedLines > cfg.MaxAddedLines {
		violations = append(violations, DiffViolation{
			Rule:    "max_added_lines",
			Message: fmt.Sprintf("diff adds %d lines, exceeding limit of %d", addedLines, cfg.MaxAddedLines),
		})
	}

	return violations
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

func parseUnifiedHeaderPath(line string) (string, bool) {
	var raw string
	switch {
	case strings.HasPrefix(line, "+++ "):
		raw = strings.TrimSpace(strings.TrimPrefix(line, "+++ "))
	case strings.HasPrefix(line, "--- "):
		raw = strings.TrimSpace(strings.TrimPrefix(line, "--- "))
	default:
		return "", false
	}

	// Strip optional tab-separated timestamp metadata.
	if tab := strings.IndexByte(raw, '\t'); tab >= 0 {
		raw = raw[:tab]
	}
	if raw == "/dev/null" {
		return raw, true
	}
	if strings.HasPrefix(raw, "a/") || strings.HasPrefix(raw, "b/") {
		raw = raw[2:]
	}
	return raw, true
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
