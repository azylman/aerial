package k8s_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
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

// requiredFluxVars lists Flux postBuild variables that intentionally have no
// fallback default because every cluster must supply them explicitly.
var requiredFluxVars = map[string]bool{
	"AERIAL_CONFIG_REPO_URL": true,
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
				if !requiredFluxVars[expr] && !strings.Contains(expr, ":=") && !strings.Contains(expr, ":-") {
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
				content:  "value: ${FOO:=bar}\nother: ${BAZ:-qux}\nrepo: ${AERIAL_CONFIG_REPO_URL}\nescaped: $${LITERAL}\n# comment ${IGNORED}\n",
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
				require.Len(t, got, tc.wantErrs, "validateFluxSubstitutions() errors")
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

		layers := append([]string{".", "infra"}, discoverAddonLayers(t, k8sDir)...)

		for _, layer := range layers {
			t.Run(layer, func(t *testing.T) {
				t.Parallel()
				cmd := exec.CommandContext(t.Context(), kubectlBin, "kustomize", "--load-restrictor=LoadRestrictionsNone", ".")
				cmd.Dir = filepath.Join(k8sDir, layer)
				out, err := cmd.CombinedOutput()
				require.NoError(t, err, "kubectl kustomize failed in %s\n%s", layer, string(out))
			})
		}
	})

	t.Run("flux_substitutions", func(t *testing.T) {
		t.Parallel()
		wsRoot := resolveRunfilesRoot()
		k8sDir := "."
		if wsRoot != "" {
			k8sDir = filepath.Join(wsRoot, "k8s")
		}

		var matches []string
		for _, pattern := range []string{"*.yaml", filepath.Join("infra", "*.yaml"), filepath.Join("addons", "*", "*.yaml")} {
			found, err := filepath.Glob(filepath.Join(k8sDir, pattern))
			require.NoError(t, err, "glob %s", pattern)
			require.NotEmpty(t, found, "no yaml files found for %s in %s", pattern, k8sDir)
			matches = append(matches, found...)
		}
		sort.Strings(matches)

		allErrs := make([]string, 0, len(matches))
		for _, path := range matches {
			data, err := os.ReadFile(path)
			require.NoError(t, err, "read %s", path)
			rel, err := filepath.Rel(k8sDir, path)
			require.NoError(t, err, "rel %s", path)
			base := filepath.Base(path)
			allErrs = append(allErrs, validateFluxSubstitutions(filepath.Join("k8s", rel), base, string(data))...)
		}
		require.Empty(t, allErrs, "Kubernetes manifest validation errors:\n%s", strings.Join(allErrs, "\n"))
	})

	t.Run("no_duplicate_resources_across_layers", testNoDuplicateResourcesAcrossLayers)
}

type k8sResourceKey struct {
	apiVersion string
	kind       string
	namespace  string
	name       string
}

func testNoDuplicateResourcesAcrossLayers(t *testing.T) {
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

	seen := make(map[k8sResourceKey]string)
	var duplicates []string

	layers := append([]string{"operators", "infra", "."}, discoverAddonLayers(t, k8sDir)...)

	for _, layer := range layers {
		cmd := exec.CommandContext(t.Context(), kubectlBin, "kustomize", "--load-restrictor=LoadRestrictionsNone", ".")
		cmd.Dir = filepath.Join(k8sDir, layer)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "kubectl kustomize failed in %s\n%s", layer, string(out))

		for _, key := range decodeResourceKeys(t, layer, out) {
			if prev, exists := seen[key]; exists {
				// Transitional exemption during opt-in addon cutover; removed in Chunk 4
				// once prospera is removed from core k8s/.
				if prev == "." && layer == filepath.Join("addons", "prospera") {
					continue
				}
				duplicates = append(duplicates, fmt.Sprintf("%s/%s %s/%s in both %q and %q", key.apiVersion, key.kind, key.namespace, key.name, prev, layer))
			} else {
				seen[key] = layer
			}
		}
	}

	require.Empty(t, duplicates, "duplicate Kubernetes resources across Flux layers:\n%s", strings.Join(duplicates, "\n"))
}

// discoverAddonLayers returns relative paths for each addon directory under k8s/addons/.
func discoverAddonLayers(t *testing.T, k8sDir string) []string {
	t.Helper()
	addonDirs, err := filepath.Glob(filepath.Join(k8sDir, "addons", "*"))
	require.NoError(t, err, "glob addons/*")
	sort.Strings(addonDirs)
	var layers []string
	for _, dir := range addonDirs {
		info, statErr := os.Stat(dir)
		require.NoError(t, statErr, "stat %s", dir)
		if !info.IsDir() {
			continue
		}
		rel, relErr := filepath.Rel(k8sDir, dir)
		require.NoError(t, relErr, "rel %s", dir)
		layers = append(layers, rel)
	}
	return layers
}

func decodeResourceKeys(t *testing.T, layer string, rendered []byte) []k8sResourceKey {
	t.Helper()
	type k8sDoc struct {
		APIVersion string `yaml:"apiVersion"`
		Kind       string `yaml:"kind"`
		Metadata   struct {
			Name      string `yaml:"name"`
			Namespace string `yaml:"namespace"`
		} `yaml:"metadata"`
	}

	var keys []k8sResourceKey
	dec := yaml.NewDecoder(bytes.NewReader(rendered))
	for {
		var doc k8sDoc
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			return keys
		}
		require.NoError(t, err, "decode rendered YAML in layer %s", layer)
		if doc.APIVersion == "" && doc.Kind == "" && doc.Metadata.Name == "" {
			continue
		}
		keys = append(keys, k8sResourceKey{
			apiVersion: doc.APIVersion,
			kind:       doc.Kind,
			namespace:  doc.Metadata.Namespace,
			name:       doc.Metadata.Name,
		})
	}
}
