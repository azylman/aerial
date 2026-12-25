// Command redact-pattern writes the OTel Collector trace-redaction config and fluent-bit
// secret redaction artifacts.
//
// It loads secret values from a shared-secrets directory (or JSON file) plus an optional
// newline-separated extra file and builds sanitizer.ValuePattern over them. -out writes
// one OTTL-escaped pattern covering every value. -statements-out writes the complete
// transform/redact trace_statements list as YAML, with the values split into groups whose
// patterns each fit -max-pattern-bytes: OTTL parse time grows super-linearly with literal
// size, so many small literals start far faster than one huge one. -values-out writes a
// NUL-delimited file of raw secret file contents from -secrets-dir for fluent-bit's legacy
// Lua redaction filter. -fts-script-out writes a self-contained Fluent Bit 5.2 FTS Lua
// redaction script with extracted targets baked into a local literal table (avoiding io).
// Only counts are ever printed.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/samber/oops"
	"gopkg.in/yaml.v3"

	"github.com/azylman/aerial/pkg/sanitizer"
)

const errDomain = "eri.redact-pattern"

const defaultMaxPatternBytes = 8192

type config struct {
	secretsDir      string
	extraFile       string
	out             string
	statementsOut   string
	valuesOut       string
	ftsScriptOut    string
	maxPatternBytes int
}

func parseFlags(args []string, stderr io.Writer) (config, error) {
	fs := flag.NewFlagSet("redact-pattern", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var cfg config
	fs.StringVar(&cfg.secretsDir, "secrets-dir", sanitizer.DefaultSharedSecretsPath, "shared secrets directory or JSON file")
	fs.StringVar(&cfg.extraFile, "extra-file", "", "optional file of newline-separated extra values")
	fs.StringVar(&cfg.out, "out", "", "output path for the single OTTL-escaped pattern")
	fs.StringVar(&cfg.statementsOut, "statements-out", "", "output path for the split transform/redact trace_statements YAML")
	fs.StringVar(&cfg.valuesOut, "values-out", "", "output path for NUL-delimited raw secret values")
	fs.StringVar(&cfg.ftsScriptOut, "fts-script-out", "", "output path for Fluent Bit 5.2 FTS Lua redaction script")
	fs.IntVar(&cfg.maxPatternBytes, "max-pattern-bytes", defaultMaxPatternBytes, "max OTTL-escaped pattern bytes per statement group")
	if err := fs.Parse(args); err != nil {
		return config{}, err
	}
	if cfg.out == "" && cfg.statementsOut == "" && cfg.valuesOut == "" && cfg.ftsScriptOut == "" {
		return config{}, oops.In(errDomain).New("-out, -statements-out, -values-out, or -fts-script-out is required")
	}
	if cfg.maxPatternBytes <= 0 {
		return config{}, oops.In(errDomain).New("-max-pattern-bytes must be positive")
	}
	return cfg, nil
}

// collectValues returns the sorted, non-empty secret values plus extra-file lines.
func collectValues(secretsDir, extraFile string) ([]string, error) {
	shared := sanitizer.LoadSharedSecrets(secretsDir)
	keys := make([]string, 0, len(shared))
	for k := range shared {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	values := make([]string, 0, len(keys))
	for _, k := range keys {
		if v := strings.TrimSpace(shared[k]); v != "" {
			values = append(values, v)
		}
	}
	if extraFile == "" {
		return values, nil
	}
	data, err := os.ReadFile(extraFile)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "read extra file")
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if v := strings.TrimSpace(line); v != "" {
			values = append(values, v)
		}
	}
	return values, nil
}

// patternBytes is the size of the OTTL string literal body redacting values.
func patternBytes(values []string) int {
	return len(sanitizer.OTTLStringBody(sanitizer.ValuePattern(values)))
}

// groupValues splits values into groups whose OTTL-escaped ValuePattern fits maxBytes.
// Whole values are packed (ValuePattern expands a value's variants, so they stay
// together), longest first, so a secret is redacted before any shorter secret that may be
// its substring. A value whose own pattern exceeds maxBytes gets a group of its own.
// Duplicates and values sanitizer ignores (too short to register) are dropped.
func groupValues(values []string, maxBytes int) [][]string {
	nothing := sanitizer.ValuePattern(nil)
	seen := make(map[string]bool, len(values))
	kept := make([]string, 0, len(values))
	for _, v := range values {
		v = strings.TrimSpace(v)
		if seen[v] || sanitizer.ValuePattern([]string{v}) == nothing {
			continue
		}
		seen[v] = true
		kept = append(kept, v)
	}
	sort.SliceStable(kept, func(i, j int) bool {
		if len(kept[i]) != len(kept[j]) {
			return len(kept[i]) > len(kept[j])
		}
		return kept[i] < kept[j]
	})
	groups := [][]string{}
	start := 0
	for i := range kept {
		if i > start && patternBytes(kept[start:i+1]) > maxBytes {
			groups = append(groups, kept[start:i:i])
			start = i
		}
	}
	if start < len(kept) {
		groups = append(groups, kept[start:])
	}
	return groups
}

// groupPatterns returns each group's OTTL-escaped pattern in order. With no groups it
// returns the match-nothing pattern so the rendered config stays valid and inert.
func groupPatterns(groups [][]string) []string {
	if len(groups) == 0 {
		return []string{sanitizer.OTTLStringBody(sanitizer.ValuePattern(nil))}
	}
	patterns := make([]string, len(groups))
	for i, g := range groups {
		patterns[i] = sanitizer.OTTLStringBody(sanitizer.ValuePattern(g))
	}
	return patterns
}

type statementContext struct {
	Context    string   `yaml:"context"`
	Statements []string `yaml:"statements"`
}

// statementTemplates are the redaction statements per OTTL context. Paths carry explicit
// context prefixes: unprefixed paths make OTTL log rewritten statements at startup, which
// would print the pattern. %s is an OTTL-escaped pattern body.
var statementTemplates = []struct {
	context   string
	templates []string
}{
	{"resource", []string{
		`replace_all_patterns(resource.attributes, "value", "%s", "[REDACTED]")`,
	}},
	{"scope", []string{
		`replace_all_patterns(scope.attributes, "value", "%s", "[REDACTED]")`,
		`replace_pattern(scope.name, "%s", "[REDACTED]")`,
	}},
	{"span", []string{
		`replace_all_patterns(span.attributes, "value", "%s", "[REDACTED]")`,
		`replace_pattern(span.name, "%s", "[REDACTED]")`,
		`replace_pattern(span.status.message, "%s", "[REDACTED]")`,
	}},
	{"spanevent", []string{
		`replace_pattern(spanevent.name, "%s", "[REDACTED]")`,
		`replace_all_patterns(spanevent.attributes, "value", "%s", "[REDACTED]")`,
	}},
}

// renderStatements renders the transform/redact trace_statements list: per context, each
// field gets one statement per pattern, in pattern order. Invalid UTF-8 is refused: YAML
// would encode it as !!binary, which the collector cannot use as a statement.
func renderStatements(patterns []string) ([]byte, error) {
	for i, p := range patterns {
		if !utf8.ValidString(p) {
			return nil, oops.In(errDomain).Errorf("statement group %d is not valid UTF-8", i)
		}
	}
	out := make([]statementContext, 0, len(statementTemplates))
	for _, c := range statementTemplates {
		sc := statementContext{Context: c.context, Statements: make([]string, 0, len(c.templates)*len(patterns))}
		for _, tmpl := range c.templates {
			for _, p := range patterns {
				sc.Statements = append(sc.Statements, strings.Replace(tmpl, "%s", p, 1))
			}
		}
		out = append(out, sc)
	}
	return yaml.Marshal(out)
}

// readSecretFiles reads all non-hidden regular files (following symlinks) in
// secretsDir sorted by filename.
func readSecretFiles(secretsDir string) ([][]byte, error) {
	entries, err := os.ReadDir(secretsDir)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "read secrets dir")
	}
	files := make([][]byte, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || entry.IsDir() {
			continue
		}
		filePath := filepath.Join(secretsDir, name)
		info, err := os.Stat(filePath)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(filePath)
		if err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "read secret file %s", name)
		}
		files = append(files, data)
	}
	return files, nil
}

// renderValues reads all non-hidden regular files in secretsDir sorted by filename and
// concatenates each file's raw bytes followed by a NUL byte (\x00).
func renderValues(secretsDir string) ([]byte, int, error) {
	files, err := readSecretFiles(secretsDir)
	if err != nil {
		return nil, 0, err
	}
	var buf bytes.Buffer
	for _, data := range files {
		buf.Write(data)
		buf.WriteByte(0)
	}
	return buf.Bytes(), len(files), nil
}

var jsonSecretKeysOrder = []string{
	"token",
	"access_token",
	"refresh_token",
	"client_secret",
	"password",
	"private_key",
}

var jsonSecretKeys = map[string]bool{
	"token":         true,
	"access_token":  true,
	"refresh_token": true,
	"client_secret": true,
	"password":      true,
	"private_key":   true,
}

var jsonSecretEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

type ftsExtraction struct {
	targets            []string
	values             int
	jsonWithoutSecrets int
}

func trimTrailingNewline(s string) string {
	if strings.HasSuffix(s, "\r\n") {
		return s[:len(s)-2]
	}
	return strings.TrimSuffix(s, "\n")
}

func addPEMLines(raw string, add func(string)) {
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line != "" && !strings.Contains(line, "-----BEGIN") && !strings.Contains(line, "-----END") {
			add(line)
		}
	}
}

func addSecretValue(raw string, add func(string)) {
	add(raw)
	add(jsonSecretEscaper.Replace(raw))
	if strings.Contains(raw, "-----BEGIN") {
		addPEMLines(raw, add)
	}
}

func skipJSONSpace(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		i++
	}
	return i
}

// scanJSONStringValues mirrors legacy redact.lua's json_string_values scanner so
// truncated, trailing-comma, concatenated, and duplicate-key JSON files retain every
// recognized "key": "string" occurrence and its raw escaped spelling.
func scanJSONStringValues(text, key string) []string {
	var out []string
	quoted := `"` + key + `"`
	pos := 0
	for pos < len(text) {
		idx := strings.Index(text[pos:], quoted)
		if idx < 0 {
			break
		}
		pos += idx + len(quoted)
		i := skipJSONSpace(text, pos)
		if i >= len(text) || text[i] != ':' {
			continue
		}
		i = skipJSONSpace(text, i+1)
		if i >= len(text) || text[i] != '"' {
			continue
		}
		start := i + 1
		i = start
		closed := false
	scan:
		for i < len(text) {
			switch text[i] {
			case '\\':
				i += 2
			case '"':
				out = append(out, text[start:i])
				pos = i + 1
				closed = true
				break scan
			default:
				i++
			}
		}
		if !closed {
			break
		}
	}
	return out
}

// legacyJSONUnescape mirrors legacy redact.lua's partial JSON unescape, decoding only
// \\, \", \/, and \n so escapes like \t, \r, and \uXXXX remain matched verbatim.
func legacyJSONUnescape(esc string) string {
	var b strings.Builder
	b.Grow(len(esc))
	for i := 0; i < len(esc); i++ {
		if esc[i] == '\\' && i+1 < len(esc) {
			switch esc[i+1] {
			case '\\', '"', '/':
				b.WriteByte(esc[i+1])
			case 'n':
				b.WriteByte('\n')
			default:
				b.WriteByte('\\')
				b.WriteByte(esc[i+1])
			}
			i++
			continue
		}
		b.WriteByte(esc[i])
	}
	return b.String()
}

func collectJSONSecrets(node any, add func(string)) int {
	found := 0
	switch v := node.(type) {
	case map[string]any:
		for k, child := range v {
			if jsonSecretKeys[k] {
				if s, ok := child.(string); ok && s != "" {
					found++
					add(s)
					continue
				}
			}
			found += collectJSONSecrets(child, add)
		}
	case []any:
		for _, child := range v {
			found += collectJSONSecrets(child, add)
		}
	}
	return found
}

func extractJSONFileSecrets(data []byte, raw string, add, addSecret func(string)) int {
	found := 0
	for _, key := range jsonSecretKeysOrder {
		for _, esc := range scanJSONStringValues(raw, key) {
			if esc == "" {
				continue
			}
			found++
			add(esc)
			if v := legacyJSONUnescape(esc); v != "" {
				addSecret(v)
			}
		}
	}
	var parsed any
	if json.Unmarshal(data, &parsed) == nil {
		found += collectJSONSecrets(parsed, addSecret)
	}
	return found
}

// extractFTSTargets reads all non-hidden regular files (following symlinks) in
// secretsDir and applies the exact extraction semantics of the legacy redact.lua
// filter. Targets are deduplicated and sorted longest-first (lexicographic tie-break).
func extractFTSTargets(secretsDir string) (ftsExtraction, error) {
	files, err := readSecretFiles(secretsDir)
	if err != nil {
		return ftsExtraction{}, err
	}
	seen := make(map[string]bool)
	targets := make([]string, 0)
	add := func(v string) {
		if v != "" && !seen[v] {
			seen[v] = true
			targets = append(targets, v)
		}
	}
	addSecret := func(v string) {
		addSecretValue(v, add)
	}
	var out ftsExtraction
	for _, data := range files {
		if len(data) == 0 {
			continue
		}
		raw := string(data)
		out.values++
		switch {
		case strings.HasPrefix(raw, "{"):
			if extractJSONFileSecrets(data, raw, add, addSecret) == 0 {
				out.jsonWithoutSecrets++
			}
		case strings.Contains(raw, "-----BEGIN"):
			addPEMLines(raw, add)
		default:
			addSecret(trimTrailingNewline(raw))
		}
	}
	sort.Slice(targets, func(i, j int) bool {
		if len(targets[i]) != len(targets[j]) {
			return len(targets[i]) > len(targets[j])
		}
		return targets[i] < targets[j]
	})
	out.targets = targets
	return out, nil
}

// escapeLuaString formats raw bytes as a double-quoted Lua string literal compatible
// with both LuaJIT and Lua 5.4. Control, NUL, DEL, and non-ASCII bytes are emitted as
// fixed 3-digit decimal escapes (\ddd) so adjacent digits remain unambiguous.
func escapeLuaString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := range len(s) {
		c := s[i]
		switch {
		case c == '\\':
			b.WriteString(`\\`)
		case c == '"':
			b.WriteString(`\"`)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\r':
			b.WriteString(`\r`)
		case c >= 0x20 && c <= 0x7e:
			b.WriteByte(c)
		default:
			b.WriteByte('\\')
			b.WriteByte('0' + c/100)
			b.WriteByte('0' + (c/10)%10)
			b.WriteByte('0' + c%10)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// renderFTSScript generates a self-contained Fluent Bit 5.2 FTS Lua policy script
// using only sandbox-allowed primitives. Secret values are embedded as escaped Lua
// literals so the script never requires filesystem access at runtime.
func renderFTSScript(extracted ftsExtraction) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "-- Generated by redact-pattern: %d targets from %d secret values (%d JSON without recognized secret fields).\n",
		len(extracted.targets), extracted.values, extracted.jsonWithoutSecrets)
	b.WriteString(`local fb = require("fluentbit")
local find, sub, concat = string.find, string.sub, table.concat
local MASK = "[REDACTED]"
local targets = {
`)
	for _, t := range extracted.targets {
		b.WriteString("  ")
		b.WriteString(escapeLuaString(t))
		b.WriteString(",\n")
	}
	b.WriteString(`}

local function replace_all(s, t, start)
  local parts, n, i = {}, 0, 1
  local a, b = start, start + #t - 1
  while a do
    parts[n + 1] = sub(s, i, a - 1)
    parts[n + 2] = MASK
    n = n + 2
    i = b + 1
    a, b = find(s, t, i, true)
  end
  parts[n + 1] = sub(s, i)
  return concat(parts)
end

local function scrub_string(s)
  local changed = false
  for i = 1, #targets do
    local t = targets[i]
    local a = find(s, t, 1, true)
    if a then
      s = replace_all(s, t, a)
      changed = true
    end
  end
  return s, changed
end

local scrub_value

local function scrub_child(container, k)
  local child = container:get(k)
  if child == nil then
    return
  end
  local ct = child:type()
  if ct == "string" then
    local s, changed = scrub_string(child:value())
    if changed then
      container:set(k, s)
    end
  elseif ct == "map" or ct == "array" then
    scrub_value(child)
  end
end

scrub_value = function(v)
  local tv = v:type()
  if tv == "map" then
    local keys = v:keys()
    for _, k in ipairs(keys) do
      scrub_child(v, k)
    end
  elseif tv == "array" then
    local n = v:len()
    for i = 1, n do
      scrub_child(v, i)
    end
  end
end

function process(log)
  if #targets > 0 and log.body ~= nil then
    scrub_value(log.body)
  end
  return fb.KEEP
end
`)
	return []byte(b.String())
}

func run(args []string, stdout, stderr io.Writer) int {
	errLog := log.New(stderr, "redact-pattern: ", 0)
	outLog := log.New(stdout, "redact-pattern: ", 0)
	cfg, err := parseFlags(args, stderr)
	if err != nil {
		errLog.Print(err)
		return 2
	}
	var values []string
	if cfg.out != "" || cfg.statementsOut != "" {
		values, err = collectValues(cfg.secretsDir, cfg.extraFile)
		if err != nil {
			errLog.Print(err)
			return 1
		}
	}
	// 0644: the files live in a pod-scoped memory emptyDir and the collector container may run as a different uid.
	if cfg.out != "" {
		body := sanitizer.OTTLStringBody(sanitizer.ValuePattern(values))
		if err := os.WriteFile(cfg.out, []byte(body), 0o644); err != nil {
			errLog.Printf("write pattern: %v", err)
			return 1
		}
		outLog.Printf("wrote pattern for %d values", len(values))
	}
	if cfg.statementsOut != "" {
		groups := groupValues(values, cfg.maxPatternBytes)
		doc, err := renderStatements(groupPatterns(groups))
		if err != nil {
			errLog.Printf("render statements: %v", err)
			return 1
		}
		if err := os.WriteFile(cfg.statementsOut, doc, 0o644); err != nil {
			errLog.Printf("write statements: %v", err)
			return 1
		}
		outLog.Printf("wrote statements for %d values in %d groups", len(values), len(groups))
	}
	if cfg.valuesOut != "" {
		data, count, err := renderValues(cfg.secretsDir)
		if err != nil {
			errLog.Printf("render values: %v", err)
			return 1
		}
		if err := os.WriteFile(cfg.valuesOut, data, 0o644); err != nil {
			errLog.Printf("write values: %v", err)
			return 1
		}
		outLog.Printf("wrote %d secret values", count)
	}
	if cfg.ftsScriptOut != "" {
		extracted, err := extractFTSTargets(cfg.secretsDir)
		if err != nil {
			errLog.Printf("extract fts targets: %v", err)
			return 1
		}
		script := renderFTSScript(extracted)
		if err := os.WriteFile(cfg.ftsScriptOut, script, 0o644); err != nil {
			errLog.Printf("write fts script: %v", err)
			return 1
		}
		if len(extracted.targets) == 0 {
			errLog.Printf("WARNING: 0 redaction targets loaded from %d secret values; logs pass through unredacted", extracted.values)
		}
		if extracted.jsonWithoutSecrets > 0 {
			errLog.Printf("WARNING: %d JSON secret values had no recognized secret fields", extracted.jsonWithoutSecrets)
		}
		outLog.Printf("wrote fts script with %d targets from %d secret values", len(extracted.targets), extracted.values)
	}
	return 0
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
