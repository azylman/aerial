package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const maxRuleMarkdownBytes int64 = 23040

var (
	ddlRegex      = regexp.MustCompile(`(?i)\b(CREATE|ALTER|DROP)\s+TABLE\b`)
	mainCallRegex = regexp.MustCompile(`\bmain\(\)`)

	migNolintRe        = regexp.MustCompile(`--\s*atlas:nolint\b`)
	migLineCommentRe   = regexp.MustCompile(`--[^\n]*`)
	migDropTableRe     = regexp.MustCompile(`(?i)\bDROP\s+TABLE\b`)
	migDropColumnRe    = regexp.MustCompile(`(?i)\bDROP\s+COLUMN\b`)
	migRenameRe        = regexp.MustCompile(`(?i)\bRENAME\s+(COLUMN|TABLE|TO)\b`)
	migAlterColTypeRe  = regexp.MustCompile(`(?i)\bALTER\s+COLUMN\b[^;]*\bTYPE\b`)
	migAddColNotNullRe = regexp.MustCompile(`(?i)\bADD\s+COLUMN\b.*\bNOT\s+NULL\b`)
	migDefaultRe       = regexp.MustCompile(`(?i)\bDEFAULT\b`)
	migCommitSHARe     = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

func isCandidateDDLFile(rel string) bool {
	if strings.HasSuffix(rel, "_test.go") || strings.HasSuffix(rel, ".test.ts") || strings.HasPrefix(filepath.Base(rel), "test_") ||
		strings.HasPrefix(rel, "scripts/") {
		return false
	}
	return strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, ".py") || strings.HasSuffix(rel, ".ts")
}

func checkNoImperativeDDL(absRoot string, targets []string) []string {
	var violations []string
	for _, rel := range targets {
		if !isCandidateDDLFile(rel) {
			continue
		}
		full := filepath.Join(absRoot, filepath.FromSlash(rel))
		data, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		lines := bytes.Split(data, []byte("\n"))
		for i, line := range lines {
			trimmed := bytes.TrimSpace(line)
			if bytes.HasPrefix(trimmed, []byte("//")) || bytes.HasPrefix(trimmed, []byte("/*")) || bytes.HasPrefix(trimmed, []byte("*")) || bytes.HasPrefix(trimmed, []byte("#")) {
				continue
			}
			if ddlRegex.Match(trimmed) {
				violations = append(violations, fmt.Sprintf("%s:%d: imperative DDL (CREATE/ALTER/DROP TABLE) detected in application code; schema changes must be declared in schema.sql", rel, i+1))
			}
		}
	}
	return violations
}

func isCandidateAnyFile(rel string) bool {
	for seg := range strings.SplitSeq(rel, "/") {
		if isExcludedDir(seg) || seg == ".." {
			return false
		}
	}
	return true
}

func checkSynapseZeroVanadis(absRoot string, targets []string) []string {
	var violations []string
	for _, rel := range targets {
		if !strings.HasPrefix(rel, "services/synapse/") {
			continue
		}
		full := filepath.Join(absRoot, filepath.FromSlash(rel))
		data, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		if bytes.Contains(bytes.ToLower(data), []byte("vanadis")) {
			violations = append(violations, rel+": reference to 'vanadis' detected; synapse must have zero Vanadis knowledge")
		}
	}
	return violations
}

func checkUTF8BOM(absRoot string, targets []string) []string {
	var violations []string
	bom := []byte{0xef, 0xbb, 0xbf}
	for _, rel := range targets {
		full := filepath.Join(absRoot, filepath.FromSlash(rel))
		data, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		if bytes.HasPrefix(data, bom) {
			violations = append(violations, rel+": invalid UTF-8 BOM detected")
		}
	}
	return violations
}

func checkNoMainInTests(absRoot string, testTargets []string) []string {
	var violations []string
	for _, rel := range testTargets {
		if !strings.HasPrefix(rel, "services/eri/") {
			continue
		}
		full := filepath.Join(absRoot, filepath.FromSlash(rel))
		data, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		for line := range bytes.SplitSeq(data, []byte("\n")) {
			trimmed := bytes.TrimSpace(line)
			if bytes.HasPrefix(trimmed, []byte("//")) || bytes.HasPrefix(trimmed, []byte("/*")) || bytes.HasPrefix(trimmed, []byte("*")) {
				continue
			}
			if mainCallRegex.Match(trimmed) {
				violations = append(violations, rel+": direct execution of main() in test file detected")
				break
			}
		}
	}
	return violations
}

func discoverManifestDirs(absRoot string) (map[string]bool, error) {
	discoveredDirs := make(map[string]bool)
	err := filepath.WalkDir(absRoot, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == absRoot {
			return nil
		}
		rel, relErr := filepath.Rel(absRoot, path)
		if relErr != nil {
			return relErr
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if len(parts) > 4 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if strings.HasPrefix(name, ".") || name == "vendor" || name == "node_modules" || name == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if name == "go.mod" || name == "Cargo.toml" || name == "pyproject.toml" || name == "package.json" {
			dir := filepath.Dir(rel)
			targetDir := "/"
			if dir != "." {
				targetDir = "/" + filepath.ToSlash(dir)
			}
			discoveredDirs[targetDir] = true
		}
		return nil
	})
	return discoveredDirs, err
}

func checkRenovateConfig(absRoot string) []string {
	discoveredDirs, err := discoverManifestDirs(absRoot)
	if err != nil {
		return []string{err.Error()}
	}
	if len(discoveredDirs) == 0 {
		return nil
	}

	renovatePath := filepath.Join(absRoot, "renovate.json")
	renovateBytes, err := os.ReadFile(renovatePath)
	if os.IsNotExist(err) {
		return []string{"renovate.json: file not found"}
	}
	if err != nil {
		return []string{err.Error()}
	}

	var cfg map[string]any
	if err := json.Unmarshal(renovateBytes, &cfg); err != nil {
		return []string{"renovate.json: invalid JSON: " + err.Error()}
	}
	if len(cfg) == 0 {
		return []string{"renovate.json: configuration must not be empty"}
	}

	return nil
}

func isRuleSizeTarget(rel string) bool {
	if rel == "GEMINI.md" || rel == "AGENTS.md" {
		return true
	}
	for _, pat := range []string{"rules/*/*.md", "rules/*/*/*.md"} {
		if ok, err := path.Match(pat, rel); err == nil && ok {
			return true
		}
	}
	return false
}

func isUnbundledVanillaUIPath(rel string) bool {
	if !strings.HasSuffix(rel, ".js") {
		return false
	}
	parts := strings.Split(rel, "/")
	if len(parts) < 4 || parts[0] != "services" || parts[1] == "" {
		return false
	}
	if parts[2] != "web" && parts[2] != "static" {
		return false
	}
	for _, seg := range parts[3 : len(parts)-1] {
		if seg == "dist" || seg == "assets" {
			return false
		}
	}
	return true
}

func checkNoUnbundledVanillaUI(absRoot string, targets []string) []string {
	var violations []string
	for _, rel := range targets {
		if !isUnbundledVanillaUIPath(rel) {
			continue
		}
		full := filepath.Join(absRoot, filepath.FromSlash(rel))
		info, err := os.Stat(full)
		if err != nil || info.IsDir() {
			continue
		}
		violations = append(violations, rel+": unbundled vanilla JS UI file detected; build UIs with Vite + React + TypeScript per .agents/skills/discord/frontend-design/SKILL.md (matching services/console/ui/)")
	}
	return violations
}

func checkRuleMarkdownSize(absRoot string, targets []string) []string {
	var violations []string
	for _, rel := range targets {
		if !isRuleSizeTarget(rel) {
			continue
		}
		full := filepath.Join(absRoot, filepath.FromSlash(rel))
		info, err := os.Stat(full)
		if err != nil || info.IsDir() {
			continue
		}
		if info.Size() > maxRuleMarkdownBytes {
			violations = append(violations, fmt.Sprintf("%s: %d bytes exceeds %d-byte rule/markdown limit", rel, info.Size(), maxRuleMarkdownBytes))
		}
	}
	return violations
}

// parseContractFile parses rel for the testify/oops invariants, returning nil
// for unreadable, unparsable or generated files.
func parseContractFile(absRoot, rel string) (*token.FileSet, *ast.File) {
	src, err := os.ReadFile(filepath.Join(absRoot, filepath.FromSlash(rel)))
	if err != nil || isGeneratedSource(src) {
		return nil, nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, rel, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, nil
	}
	return fset, f
}

// importNames maps the local name of each imported package path in f.
func importNames(f *ast.File) map[string]string {
	names := make(map[string]string)
	for _, imp := range f.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		name := path.Base(p)
		if imp.Name != nil {
			name = imp.Name.Name
		}
		names[name] = p
	}
	return names
}

// selectorCall returns the package-qualified callee of call ("pkg", "Fn").
func selectorCall(call *ast.CallExpr) (string, string, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", "", false
	}
	x, ok := sel.X.(*ast.Ident)
	if !ok {
		return "", "", false
	}
	return x.Name, sel.Sel.Name, true
}

// checkNoStdlibErrors flags fmt.Errorf anywhere and errors.New inside function
// bodies in non-test Go files; package-level sentinels stay stdlib.
func checkNoStdlibErrors(absRoot string, targets []string) []string {
	var violations []string
	for _, rel := range targets {
		if strings.HasSuffix(rel, "_test.go") || !strings.HasSuffix(rel, ".go") {
			continue
		}
		fset, f := parseContractFile(absRoot, rel)
		if f == nil {
			continue
		}
		imports := importNames(f)
		depth := 0
		var stack []ast.Node
		ast.Inspect(f, func(n ast.Node) bool {
			if n == nil {
				top := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				switch top.(type) {
				case *ast.FuncDecl, *ast.FuncLit:
					depth--
				}
				return true
			}
			stack = append(stack, n)
			switch node := n.(type) {
			case *ast.FuncDecl, *ast.FuncLit:
				depth++
			case *ast.CallExpr:
				pkg, fn, ok := selectorCall(node)
				if !ok {
					break
				}
				line := fset.Position(node.Pos()).Line
				switch {
				case imports[pkg] == "fmt" && fn == "Errorf":
					violations = append(violations, fmt.Sprintf("%s:%d: fmt.Errorf is banned in production code; use oops.In(errDomain).Wrapf(err, ...) for a trailing \": %%w\", otherwise oops.In(errDomain).Errorf(...)", rel, line))
				case imports[pkg] == "errors" && fn == "New" && depth > 0:
					violations = append(violations, fmt.Sprintf("%s:%d: errors.New inside a function is banned; use oops.In(errDomain).New(...) (package-level sentinels may stay stdlib)", rel, line))
				}
			}
			return true
		})
	}
	return violations
}

// testingParamTypes are the parameter types whose Fatal/Error methods must be
// replaced by require/assert.
var testingParamTypes = map[string]bool{"T": true, "B": true, "F": true, "TB": true}

// isTestingType reports whether typ is *testing.T, *testing.B, *testing.F or
// testing.TB for the file's local name of the testing package.
func isTestingType(typ ast.Expr, testingPkg string) bool {
	star, isPtr := typ.(*ast.StarExpr)
	if isPtr {
		typ = star.X
	}
	sel, ok := typ.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok || pkg.Name != testingPkg || !testingParamTypes[sel.Sel.Name] {
		return false
	}
	return isPtr != (sel.Sel.Name == "TB")
}

// funcScope maps every receiver and parameter name declared by a function to
// whether it is a testing handle, so inner declarations shadow outer ones.
func funcScope(recv *ast.FieldList, ft *ast.FuncType, testingPkg string) map[string]bool {
	names := make(map[string]bool)
	for _, list := range []*ast.FieldList{recv, ft.Params} {
		if list == nil {
			continue
		}
		for _, field := range list.List {
			isT := isTestingType(field.Type, testingPkg)
			for _, n := range field.Names {
				names[n.Name] = isT
			}
		}
	}
	return names
}

// isTestingHandle resolves name through the enclosing function scopes,
// innermost first.
func isTestingHandle(scopes []map[string]bool, name string) bool {
	for _, scope := range slices.Backward(scopes) {
		if isT, ok := scope[name]; ok {
			return isT
		}
	}
	return false
}

var bannedTestingMethods = map[string]bool{"Fatal": true, "Fatalf": true, "Error": true, "Errorf": true}

// checkTestifyAssertions flags Fatal/Fatalf/Error/Errorf calls on a testing
// parameter of the enclosing function or closure (closures see outer
// parameters unless they redeclare the name) in _test.go files.
func checkTestifyAssertions(absRoot string, testTargets []string) []string {
	var violations []string
	for _, rel := range testTargets {
		if !strings.HasSuffix(rel, "_test.go") {
			continue
		}
		fset, f := parseContractFile(absRoot, rel)
		if f == nil {
			continue
		}
		testingPkg := ""
		for name, p := range importNames(f) {
			if p == "testing" {
				testingPkg = name
			}
		}
		if testingPkg == "" {
			continue
		}
		var scopes []map[string]bool
		var stack []ast.Node
		ast.Inspect(f, func(n ast.Node) bool {
			if n == nil {
				top := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				switch top.(type) {
				case *ast.FuncDecl, *ast.FuncLit:
					scopes = scopes[:len(scopes)-1]
				}
				return true
			}
			stack = append(stack, n)
			switch node := n.(type) {
			case *ast.FuncDecl:
				scopes = append(scopes, funcScope(node.Recv, node.Type, testingPkg))
			case *ast.FuncLit:
				scopes = append(scopes, funcScope(nil, node.Type, testingPkg))
			case *ast.CallExpr:
				recv, method, ok := selectorCall(node)
				if !ok || !bannedTestingMethods[method] || !isTestingHandle(scopes, recv) {
					break
				}
				violations = append(violations, fmt.Sprintf("%s:%d: %s.%s is banned; use require.<Specific> for Fatal/Fatalf and assert.<Specific> for Error/Errorf (testify)", rel, fset.Position(node.Pos()).Line, recv, method))
			}
			return true
		})
	}
	return violations
}

type migrationCheckpoint struct {
	Commit string `json:"commit"`
	Reason string `json:"reason"`
}

type migrationCheckpointsFile struct {
	Checkpoints []migrationCheckpoint `json:"checkpoints"`
}

func validateMigrationCheckpoints(data []byte, prevCount int) bool {
	var parsed migrationCheckpointsFile
	if err := json.Unmarshal(data, &parsed); err != nil {
		return false
	}
	if len(parsed.Checkpoints) <= prevCount {
		return false
	}
	for _, cp := range parsed.Checkpoints {
		if !migCommitSHARe.MatchString(cp.Commit) || strings.TrimSpace(cp.Reason) == "" {
			return false
		}
	}
	return true
}

func detectDestructiveMigrationDDL(sql string) []string {
	cleaned := migLineCommentRe.ReplaceAllString(sql, " ")
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	var findings []string
	if migDropTableRe.MatchString(cleaned) {
		findings = append(findings, "DROP TABLE")
	}
	if migDropColumnRe.MatchString(cleaned) {
		findings = append(findings, "DROP COLUMN")
	}
	if migRenameRe.MatchString(cleaned) {
		findings = append(findings, "RENAME COLUMN/TABLE")
	}
	if migAlterColTypeRe.MatchString(cleaned) {
		findings = append(findings, "ALTER COLUMN ... TYPE")
	}
	for stmt := range strings.SplitSeq(cleaned, ";") {
		if migAddColNotNullRe.MatchString(stmt) && !migDefaultRe.MatchString(stmt) {
			findings = append(findings, "ADD COLUMN ... NOT NULL without DEFAULT")
			break
		}
	}
	return findings
}

func checkMigrationLintDDL(relPath, sql string, checkpointsJSON []byte, prevCheckpointCount int) []string {
	findings := detectDestructiveMigrationDDL(sql)
	if len(findings) == 0 {
		return nil
	}
	joined := strings.Join(findings, ", ")
	if !migNolintRe.MatchString(sql) {
		return []string{fmt.Sprintf("%s: destructive/backward-incompatible DDL detected (%s); add '-- atlas:nolint' and record an upgrade checkpoint", relPath, joined)}
	}
	if !validateMigrationCheckpoints(checkpointsJSON, prevCheckpointCount) {
		return []string{fmt.Sprintf("%s: '-- atlas:nolint' present for (%s) but checkpoints.json lacks a new valid 40-char commit SHA entry", relPath, joined)}
	}
	return nil
}
