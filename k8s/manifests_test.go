package k8s_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func resolveRunfilesRoot() string {
	srcDir := os.Getenv("TEST_SRCDIR")
	if srcDir == "" {
		return ""
	}
	ws := os.Getenv("TEST_WORKSPACE")
	if ws == "" {
		ws = "_main"
	}
	return filepath.Join(srcDir, ws)
}

type lineEntry struct {
	num  int
	text string
}

func validateFluxSubstitutions(relPath, basename, content string) []string {
	if basename == "kustomization.yaml" {
		return nil
	}

	lines := strings.Split(content, "\n")
	var docs [][]lineEntry
	var cur []lineEntry
	for idx, line := range lines {
		if strings.TrimRight(line, " \t\r") == "---" {
			if len(cur) > 0 {
				docs = append(docs, cur)
				cur = nil
			}
			continue
		}
		cur = append(cur, lineEntry{num: idx + 1, text: line})
	}
	if len(cur) > 0 {
		docs = append(docs, cur)
	}

	var errs []string
	for _, doc := range docs {
		if docDisablesFluxSubstitute(doc) {
			continue
		}
		for _, entry := range doc {
			trimmed := strings.TrimSpace(entry.text)
			if strings.HasPrefix(trimmed, "#") {
				continue
			}
			for _, expr := range findUnescapedFluxVars(entry.text) {
				if !strings.Contains(expr, ":=") && !strings.Contains(expr, ":-") {
					errs = append(errs, fmt.Sprintf("%s:%d: unescaped ${%s} without Flux default (:= or :-) or kustomize.toolkit.fluxcd.io/substitute: disabled", relPath, entry.num, expr))
				}
			}
		}
	}
	return errs
}

func docDisablesFluxSubstitute(doc []lineEntry) bool {
	for _, entry := range doc {
		if strings.Contains(entry.text, "kustomize.toolkit.fluxcd.io/substitute: disabled") {
			return true
		}
	}
	return false
}

func findUnescapedFluxVars(line string) []string {
	var exprs []string
	for i := 0; i < len(line)-1; i++ {
		if line[i] != '$' || line[i+1] != '{' {
			continue
		}
		if i > 0 && line[i-1] == '$' {
			continue
		}
		end := strings.IndexByte(line[i+2:], '}')
		if end < 0 {
			break
		}
		expr := line[i+2 : i+2+end]
		if expr != "" {
			exprs = append(exprs, expr)
		}
		i += 2 + end
	}
	return exprs
}

func TestK8sManifests(t *testing.T) {
	t.Parallel()

	t.Run("flux_substitution_parser", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name     string
			basename string
			content  string
			wantErrs int
		}{
			{
				name:     "valid_defaults_and_escaped",
				basename: "app.yaml",
				content:  "value: ${FOO:=bar}\nother: ${BAZ:-qux}\nescaped: $${LITERAL}\n# comment ${IGNORED}\n",
				wantErrs: 0,
			},
			{
				name:     "kustomization_skipped",
				basename: "kustomization.yaml",
				content:  "value: ${UNESCAPED}\n",
				wantErrs: 0,
			},
			{
				name:     "substitute_disabled_doc_skipped",
				basename: "disabled.yaml",
				content:  "metadata:\n  annotations:\n    kustomize.toolkit.fluxcd.io/substitute: disabled\ndata:\n  x: ${UNESCAPED}\n---\ndata:\n  y: ${BAD_VAR}\n",
				wantErrs: 1,
			},
			{
				name:     "substitute_disabled_indented_separator_preserved",
				basename: "configmap.yaml",
				content:  "metadata:\n  annotations:\n    kustomize.toolkit.fluxcd.io/substitute: disabled\ndata:\n  doc.md: |\n    ---\n    title: ${UNESCAPED}\n",
				wantErrs: 0,
			},
			{
				name:     "unescaped_var_flagged",
				basename: "bad.yaml",
				content:  "env:\n  - name: A\n    value: ${MISSING_DEFAULT}\n",
				wantErrs: 1,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				got := validateFluxSubstitutions("k8s/"+tc.basename, tc.basename, tc.content)
				if len(got) != tc.wantErrs {
					t.Fatalf("validateFluxSubstitutions() returned %d errors (%v), want %d", len(got), got, tc.wantErrs)
				}
			})
		}
	})

	t.Run("kustomize_render", func(t *testing.T) {
		t.Parallel()
		wsRoot := resolveRunfilesRoot()
		k8sDir := "."
		if wsRoot != "" {
			k8sDir = filepath.Join(wsRoot, "k8s")
		}

		kubectlBin := os.Getenv("KUBECTL_BIN")
		if kubectlBin == "" {
			kubectlBin = "kubectl"
		} else if !filepath.IsAbs(kubectlBin) && wsRoot != "" {
			kubectlBin = filepath.Join(wsRoot, kubectlBin)
		}

		cmd := exec.CommandContext(t.Context(), kubectlBin, "kustomize", "--load-restrictor=LoadRestrictionsNone", ".")
		cmd.Dir = k8sDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("kubectl kustomize failed: %v\n%s", err, string(out))
		}
	})

	t.Run("flux_substitutions", func(t *testing.T) {
		t.Parallel()
		wsRoot := resolveRunfilesRoot()
		k8sDir := "."
		if wsRoot != "" {
			k8sDir = filepath.Join(wsRoot, "k8s")
		}

		matches, err := filepath.Glob(filepath.Join(k8sDir, "*.yaml"))
		if err != nil {
			t.Fatalf("glob k8s yaml: %v", err)
		}
		if len(matches) == 0 {
			t.Fatalf("no yaml files found in %s", k8sDir)
		}
		sort.Strings(matches)

		allErrs := make([]string, 0, len(matches))
		for _, path := range matches {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			base := filepath.Base(path)
			allErrs = append(allErrs, validateFluxSubstitutions(filepath.Join("k8s", base), base, string(data))...)
		}
		if len(allErrs) > 0 {
			t.Fatalf("Kubernetes manifest validation errors:\n%s", strings.Join(allErrs, "\n"))
		}
	})
}
