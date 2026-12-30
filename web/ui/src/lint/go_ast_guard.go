//go:build ignore

// Command go_ast_guard scans non-test Go source files using go/parser and
// go/ast for hand-written <style> blocks, inline HTML style attributes, raw
// hex fill/stroke attributes, legacy --mm-*/--hud-* variables, and inline CSS
// rules. Invoked by aerial-ui-lint via `go run`.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

type lintConfig struct {
	Ignore       []string      `json:"ignore"`
	GoExemptions []goExemption `json:"goExemptions"`
}

type goExemption struct {
	File string `json:"file"`
	Line string `json:"line"`
}

var (
	skipDirs = map[string]bool{
		".git":             true,
		"node_modules":     true,
		"dist":             true,
		"dist-pkg":         true,
		"storybook-static": true,
		"vendor":           true,
		"testdata":         true,
	}
	styleTagRE    = regexp.MustCompile(`(?i)<style([ \t>/]|$)`)
	styleAttrRE   = regexp.MustCompile(`(?i)style=(\\"|["'])`)
	rawHexSvgRE   = regexp.MustCompile(`(?i)(fill|stroke)\s*=\s*(\\"|["'])?\s*#(?:[0-9a-f]{8}|[0-9a-f]{6}|[0-9a-f]{4}|[0-9a-f]{3})\b`)
	legacyVarRE   = regexp.MustCompile(`--(mm|hud)-[a-zA-Z0-9_-]*`)
	inlineCSSRule = regexp.MustCompile(`(?i)(^|[^a-z0-9_-])(background-color|background|border-color|color|fill|stroke|font-family|box-shadow)[ \t]*:[^=]`)
)

func loadConfig(path string) (lintConfig, error) {
	var cfg lintConfig
	if path == "" {
		return cfg, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func isIgnoredPath(rel string, ignore []string) bool {
	if rel == "deploy/examples" || strings.HasPrefix(rel, "deploy/examples/") {
		return true
	}
	for _, entry := range ignore {
		clean := strings.TrimSuffix(filepath.ToSlash(strings.TrimPrefix(entry, "./")), "/")
		if clean == "" {
			continue
		}
		if rel == clean || strings.HasPrefix(rel, clean+"/") {
			return true
		}
	}
	return false
}

func isExempt(rel string, lineText string, exemptions []goExemption) bool {
	trimmed := strings.TrimSpace(lineText)
	for _, ex := range exemptions {
		exFile := filepath.ToSlash(strings.TrimPrefix(ex.File, "./"))
		if rel == exFile && trimmed == strings.TrimSpace(ex.Line) {
			return true
		}
	}
	return false
}

func checkLine(rel string, lineNum int, lineText string, exemptions []goExemption) []string {
	if isExempt(rel, lineText, exemptions) {
		return nil
	}
	var errs []string
	if styleTagRE.MatchString(lineText) {
		errs = append(errs, fmt.Sprintf("%s:%d: hand-written <style> block in Go is forbidden", rel, lineNum))
	}
	if styleAttrRE.MatchString(lineText) {
		errs = append(errs, fmt.Sprintf("%s:%d: inline HTML style attribute in Go is forbidden", rel, lineNum))
	}
	if rawHexSvgRE.MatchString(lineText) {
		errs = append(errs, fmt.Sprintf("%s:%d: raw hex fill/stroke attribute in Go is forbidden", rel, lineNum))
	}
	if m := legacyVarRE.FindString(lineText); m != "" {
		errs = append(errs, fmt.Sprintf("%s:%d: legacy CSS variable %q in Go is forbidden", rel, lineNum, m))
	}
	if inlineCSSRule.MatchString(lineText) {
		errs = append(errs, fmt.Sprintf("%s:%d: inline CSS rule in Go is forbidden", rel, lineNum))
	}
	return errs
}

func scanFile(absPath, rel string, exemptions []goExemption) ([]string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, absPath, nil, 0)
	if err != nil {
		return nil, err
	}
	var errs []string
	seen := make(map[string]bool)
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		unquoted, err := strconv.Unquote(lit.Value)
		if err != nil {
			unquoted = lit.Value
		}
		startLine := fset.Position(lit.Pos()).Line
		lines := strings.Split(unquoted, "\n")
		for idx, lineText := range lines {
			for _, msg := range checkLine(rel, startLine+idx, lineText, exemptions) {
				if !seen[msg] {
					seen[msg] = true
					errs = append(errs, msg)
				}
			}
		}
		return true
	})
	return errs, nil
}

func main() {
	root := flag.String("root", ".", "repository root directory")
	configPath := flag.String("config", "", "optional .aerial-ui-lint.json config path")
	flag.Parse()

	absRoot, err := filepath.Abs(*root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "🚨 [aerial-ui-lint] resolve root: %v\n", err)
		os.Exit(1)
	}

	cfgPath := *configPath
	if cfgPath == "" {
		candidate := filepath.Join(absRoot, ".aerial-ui-lint.json")
		if _, statErr := os.Stat(candidate); statErr == nil {
			cfgPath = candidate
		}
	}
	cfg, err := loadConfig(cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "🚨 [aerial-ui-lint] read config %s: %v\n", cfgPath, err)
		os.Exit(1)
	}

	var violations []string
	err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		name := d.Name()
		if d.IsDir() {
			if skipDirs[name] || strings.HasPrefix(name, "bazel-") {
				return filepath.SkipDir
			}
			rel, relErr := filepath.Rel(absRoot, path)
			if relErr == nil && rel != "." && isIgnoredPath(filepath.ToSlash(rel), cfg.Ignore) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		rel, relErr := filepath.Rel(absRoot, path)
		if relErr != nil {
			return relErr
		}
		slashRel := filepath.ToSlash(rel)
		if isIgnoredPath(slashRel, cfg.Ignore) {
			return nil
		}
		// Skip the linter's own Go source file.
		if strings.HasSuffix(slashRel, "/go_ast_guard.go") || slashRel == "go_ast_guard.go" {
			return nil
		}
		errs, scanErr := scanFile(path, slashRel, cfg.GoExemptions)
		if scanErr != nil {
			return scanErr
		}
		violations = append(violations, errs...)
		return nil
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "🚨 [aerial-ui-lint] go AST scan failed: %v\n", err)
		os.Exit(1)
	}
	if len(violations) > 0 {
		for _, v := range violations {
			fmt.Fprintf(os.Stderr, "🚨 [aerial-ui-lint] %s\n", v)
		}
		os.Exit(1)
	}
}
