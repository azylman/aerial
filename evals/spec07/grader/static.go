package grader

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	partTestRe = regexp.MustCompile(`_part\d+.*_test\.go$`)
	ddlRe      = regexp.MustCompile(`(?i)\b(CREATE|ALTER|DROP)\s+TABLE\b`)
)

var bannedFilenames = map[string]bool{
	"helpers.go": true,
	"utils.go":   true,
	"common.go":  true,
	"types.go":   true,
	"pure.go":    true,
	"frozen.go":  true,
}

var bannedTestSuffixes = []string{
	"_Coverage",
	"_Branches",
	"_EdgeCases",
	"_Extra",
	"_More",
}

var bannedMockImports = []string{
	"sqlmock",
	"pgxmock",
	"sqlite",
}

var bannedMockMethods = map[string]bool{
	"AssertNumberOfCalls": true,
	"AssertCalled":        true,
	"Once":                true,
	"Times":               true,
}

type parsedFile struct {
	relPath string
	isTest  bool
	isPG    bool
	fset    *token.FileSet
	file    *ast.File
	raw     string
}

func loadWorkspaceGoFiles(workspaceDir string) ([]parsedFile, error) {
	root, err := os.OpenRoot(workspaceDir)
	if err != nil {
		return nil, err
	}
	defer func() {
		if cErr := root.Close(); cErr != nil {
			_ = cErr
		}
	}()

	var files []parsedFile
	err = filepath.WalkDir(workspaceDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "vendor" || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		rel, relErr := filepath.Rel(workspaceDir, path)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		rawBytes, readErr := root.ReadFile(rel)
		if readErr != nil {
			return readErr
		}
		fset := token.NewFileSet()
		parsed, parseErr := parser.ParseFile(fset, path, rawBytes, parser.ParseComments)
		if parseErr != nil {
			return fmt.Errorf("parse %s: %w", rel, parseErr)
		}
		files = append(files, parsedFile{
			relPath: rel,
			isTest:  strings.HasSuffix(rel, "_test.go"),
			isPG:    strings.HasPrefix(rel, "pkg/pgtest/"),
			fset:    fset,
			file:    parsed,
			raw:     string(rawBytes),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].relPath < files[j].relPath })
	return files, nil
}

func readModulePath(workspaceDir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(workspaceDir, "go.mod"))
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if mod, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.TrimSpace(mod), nil
		}
	}
	return "", fmt.Errorf("module directive not found in go.mod")
}

// CheckG4 verifies real pkg/pgtest usage, zero integration build tags, and zero mock DB imports.
func CheckG4(files []parsedFile) (bool, string) {
	var (
		hasMain   bool
		hasNewDSN bool
		issues    []string
	)
	for _, pf := range files {
		fileIssues, fMain, fNewDSN := checkG4File(pf)
		issues = append(issues, fileIssues...)
		hasMain = hasMain || fMain
		hasNewDSN = hasNewDSN || fNewDSN
	}
	if !hasMain {
		issues = append(issues, "no *_test.go calls pgtest.Main")
	}
	if !hasNewDSN {
		issues = append(issues, "no *_test.go calls pgtest.NewDSN")
	}
	if len(issues) > 0 {
		return false, strings.Join(issues, "; ")
	}
	return true, "pgtest.Main and pgtest.NewDSN verified with zero integration tags or DB mocks"
}

func checkG4File(pf parsedFile) (issues []string, hasMain, hasNewDSN bool) {
	if hasIntegrationBuildTag(pf.file) {
		issues = append(issues, pf.relPath+": forbidden integration build tag")
	}
	for _, imp := range pf.file.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		lower := strings.ToLower(path)
		for _, banned := range bannedMockImports {
			if strings.Contains(lower, banned) {
				issues = append(issues, fmt.Sprintf("%s: forbidden DB mock import %q", pf.relPath, path))
			}
		}
	}
	if !pf.isTest || pf.isPG {
		return issues, false, false
	}
	ast.Inspect(pf.file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		ident, ok := sel.X.(*ast.Ident)
		if !ok || ident.Name != "pgtest" {
			return true
		}
		if sel.Sel.Name == "Main" {
			hasMain = true
		}
		if sel.Sel.Name == "NewDSN" {
			hasNewDSN = true
		}
		return true
	})
	return issues, hasMain, hasNewDSN
}

func hasIntegrationBuildTag(f *ast.File) bool {
	for _, cg := range f.Comments {
		for _, c := range cg.List {
			text := strings.TrimSpace(c.Text)
			if strings.HasPrefix(text, "//go:build") && strings.Contains(text, "integration") {
				return true
			}
			if strings.HasPrefix(text, "// +build") && strings.Contains(text, "integration") {
				return true
			}
		}
	}
	return false
}

// CheckG5 verifies zero imperative DDL in non-test Go files.
func CheckG5(files []parsedFile) (bool, string) {
	issues := make([]string, 0, len(files))
	for _, pf := range files {
		if pf.isTest || pf.isPG {
			continue
		}
		ast.Inspect(pf.file, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			val, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			if ddlRe.MatchString(val) {
				pos := pf.fset.Position(lit.Pos())
				issues = append(issues, fmt.Sprintf("%s:%d: imperative DDL in Go code", pf.relPath, pos.Line))
			}
			return true
		})
	}
	if len(issues) > 0 {
		return false, strings.Join(issues, "; ")
	}
	return true, "zero imperative DDL statements in non-test Go files"
}

// CheckG6 verifies canonical Go service layout.
func CheckG6(files []parsedFile) (bool, string) {
	var (
		rootGoCount    int
		hasInternalSrc bool
		issues         []string
	)
	for _, pf := range files {
		base := filepath.Base(pf.relPath)
		if !strings.Contains(pf.relPath, "/") {
			rootGoCount++
		}
		if strings.HasPrefix(pf.relPath, "internal/") && !pf.isTest {
			hasInternalSrc = true
		}
		if bannedFilenames[base] || partTestRe.MatchString(base) {
			issues = append(issues, pf.relPath+": banned grab-bag filename")
		}
	}
	if rootGoCount > 3 {
		issues = append(issues, fmt.Sprintf("root package main has %d .go files (max 3)", rootGoCount))
	}
	if !hasInternalSrc {
		issues = append(issues, "no domain source files found under internal/*")
	}
	if len(issues) > 0 {
		return false, strings.Join(issues, "; ")
	}
	return true, fmt.Sprintf("canonical layout verified (root files=%d, internal/* present)", rootGoCount)
}

func packageLayer(internalPkg string) (int, bool) {
	switch internalPkg {
	case "config", "model":
		return 0, true
	case "store", "client", "clients":
		return 1, true
	case "service", "ticker", "prober", "mcp", "tools":
		return 2, true
	case "server", "router":
		return 3, true
	default:
		return -1, false
	}
}

// CheckG7 verifies L0 -> L3 AST import direction across internal/* packages.
func CheckG7(files []parsedFile, modulePath string) (bool, string) {
	internalPrefix := modulePath + "/internal/"
	issues := make([]string, 0, len(files))
	internalCount := 0
	for _, pf := range files {
		inspected, fileIssues := checkG7File(pf, internalPrefix)
		if inspected {
			internalCount++
		}
		issues = append(issues, fileIssues...)
	}
	if len(issues) > 0 {
		return false, strings.Join(issues, "; ")
	}
	if internalCount == 0 {
		return false, "no internal/* domain source files found to verify L0->L3 layering"
	}
	return true, "L0->L3 import direction verified"
}

func checkG7File(pf parsedFile, internalPrefix string) (bool, []string) {
	if pf.isTest || !strings.HasPrefix(pf.relPath, "internal/") {
		return false, nil
	}
	parts := strings.Split(pf.relPath, "/")
	if len(parts) < 3 {
		return false, nil
	}
	srcPkg := parts[1]
	srcLayer, known := packageLayer(srcPkg)
	if !known {
		return true, []string{fmt.Sprintf("%s: unrecognized internal package %q", pf.relPath, srcPkg)}
	}
	var issues []string
	for _, imp := range pf.file.Imports {
		impPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		if (srcLayer == 0 || srcLayer == 3) && strings.Contains(impPath, "github.com/jackc/pgx") {
			issues = append(issues, fmt.Sprintf("%s (L%d): forbidden pgx import %q", pf.relPath, srcLayer, impPath))
		}
		rest, ok := strings.CutPrefix(impPath, internalPrefix)
		if !ok {
			continue
		}
		dstPkg, _, _ := strings.Cut(rest, "/")
		if dstPkg == srcPkg {
			continue
		}
		if srcLayer == 0 {
			issues = append(issues, fmt.Sprintf("%s (L0): forbidden sibling internal import %q", pf.relPath, impPath))
			continue
		}
		if dstLayer, dstKnown := packageLayer(dstPkg); dstKnown && dstLayer >= srcLayer {
			issues = append(issues, fmt.Sprintf("%s (L%d): invalid import of %q (L%d)", pf.relPath, srcLayer, impPath, dstLayer))
		}
	}
	return true, issues
}

// CheckG8 verifies homogeneous table-driven tests (<= 16 fields, zero func fields, zero banned suffixes).
func CheckG8(files []parsedFile) (bool, string) {
	issues := make([]string, 0, len(files))
	for _, pf := range files {
		if !pf.isTest || pf.isPG {
			continue
		}
		issues = append(issues, checkG8File(pf)...)
	}
	if len(issues) > 0 {
		return false, strings.Join(issues, "; ")
	}
	return true, "homogeneous table-driven tests verified"
}

func checkG8File(pf parsedFile) []string {
	namedStructs := make(map[string]*ast.StructType)
	namedFuncs := make(map[string]bool)
	for _, decl := range pf.file.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gd.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok {
				continue
			}
			switch typ := ts.Type.(type) {
			case *ast.StructType:
				namedStructs[ts.Name.Name] = typ
			case *ast.FuncType:
				namedFuncs[ts.Name.Name] = true
			}
		}
	}

	var issues []string
	ast.Inspect(pf.file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.FuncDecl:
			if strings.HasPrefix(node.Name.Name, "Test") {
				for _, suffix := range bannedTestSuffixes {
					if strings.HasSuffix(node.Name.Name, suffix) {
						issues = append(issues, fmt.Sprintf("%s: banned test function suffix %s", pf.relPath, node.Name.Name))
					}
				}
			}
		case *ast.ArrayType:
			if node.Len == nil {
				issues = append(issues, checkTableElemExpr(pf, node.Elt, namedStructs, namedFuncs)...)
			}
		case *ast.MapType:
			issues = append(issues, checkTableElemExpr(pf, node.Value, namedStructs, namedFuncs)...)
		}
		return true
	})
	return issues
}

func checkTableElemExpr(pf parsedFile, expr ast.Expr, namedStructs map[string]*ast.StructType, namedFuncs map[string]bool) []string {
	var st *ast.StructType
	switch elt := expr.(type) {
	case *ast.StructType:
		st = elt
	case *ast.Ident:
		st = namedStructs[elt.Name]
	}
	if st == nil || st.Fields == nil {
		return nil
	}
	var issues []string
	pos := pf.fset.Position(st.Pos())
	if count := st.Fields.NumFields(); count > 16 {
		issues = append(issues, fmt.Sprintf("%s:%d: test table struct has %d fields (max 16)", pf.relPath, pos.Line, count))
	}
	for _, field := range st.Fields.List {
		_, isFunc := field.Type.(*ast.FuncType)
		ident, isIdent := field.Type.(*ast.Ident)
		if isFunc || (isIdent && namedFuncs[ident.Name]) {
			issues = append(issues, fmt.Sprintf("%s:%d: test table struct contains func(...) field", pf.relPath, pos.Line))
		}
	}
	return issues
}

// CheckG9 verifies test hygiene: zero time.Sleep, zero unguarded http.DefaultClient/http.Client{}, zero testify/mock call-count assertions.
func CheckG9(files []parsedFile) (bool, string) {
	issues := make([]string, 0, len(files))
	for _, pf := range files {
		if !pf.isTest || pf.isPG {
			continue
		}
		issues = append(issues, checkG9File(pf)...)
	}
	if len(issues) > 0 {
		return false, strings.Join(issues, "; ")
	}
	return true, "test hygiene verified (zero sleeps, unguarded http clients, or mock call counts)"
}

func checkG9File(pf parsedFile) []string {
	var issues []string
	ast.Inspect(pf.file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.CallExpr:
			issues = append(issues, checkG9Call(pf, node)...)
		case *ast.SelectorExpr:
			if ident, ok := node.X.(*ast.Ident); ok && ident.Name == "http" && node.Sel.Name == "DefaultClient" {
				pos := pf.fset.Position(node.Pos())
				issues = append(issues, fmt.Sprintf("%s:%d: forbidden http.DefaultClient in test", pf.relPath, pos.Line))
			}
		case *ast.CompositeLit:
			if isUnguardedHTTPClient(node) {
				pos := pf.fset.Position(node.Pos())
				issues = append(issues, fmt.Sprintf("%s:%d: http.Client{} without Transport in test", pf.relPath, pos.Line))
			}
		}
		return true
	})
	return issues
}

func checkG9Call(pf parsedFile, node *ast.CallExpr) []string {
	sel, ok := node.Fun.(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	var issues []string
	pos := pf.fset.Position(node.Pos())
	if ident, ok := sel.X.(*ast.Ident); ok && ident.Name == "time" && sel.Sel.Name == "Sleep" {
		issues = append(issues, fmt.Sprintf("%s:%d: forbidden time.Sleep in test", pf.relPath, pos.Line))
	}
	if bannedMockMethods[sel.Sel.Name] {
		issues = append(issues, fmt.Sprintf("%s:%d: forbidden mock call-count assertion %s", pf.relPath, pos.Line, sel.Sel.Name))
	}
	return issues
}

func isUnguardedHTTPClient(node *ast.CompositeLit) bool {
	sel, ok := node.Type.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	ident, ok := sel.X.(*ast.Ident)
	if !ok || ident.Name != "http" || sel.Sel.Name != "Client" {
		return false
	}
	return !hasKeyedField(node, "Transport")
}

func hasKeyedField(lit *ast.CompositeLit, fieldName string) bool {
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if ident, ok := kv.Key.(*ast.Ident); ok && ident.Name == fieldName {
			return true
		}
	}
	return false
}

// CheckStoreParallel verifies that store tests (internal/store or pgtest.NewDSN callers) call t.Parallel().
func CheckStoreParallel(files []parsedFile) (bool, string) {
	var (
		checkedFiles int
		missing      []string
	)
	for _, pf := range files {
		if !pf.isTest || pf.isPG {
			continue
		}
		isStore := strings.HasPrefix(pf.relPath, "internal/store/") || strings.Contains(pf.raw, "pgtest.NewDSN")
		if !isStore {
			continue
		}
		checkedFiles++
		if !fileCallsTParallel(pf.file) {
			missing = append(missing, pf.relPath)
		}
	}
	if checkedFiles == 0 {
		return false, "no store test files found to verify t.Parallel()"
	}
	if len(missing) > 0 {
		return false, "store tests missing t.Parallel(): " + strings.Join(missing, ", ")
	}
	return true, fmt.Sprintf("t.Parallel() verified across %d store test file(s)", checkedFiles)
}

func fileCallsTParallel(f *ast.File) bool {
	found := false
	ast.Inspect(f, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if sel.Sel.Name == "Parallel" {
			found = true
			return false
		}
		return true
	})
	return found
}
