package k8s_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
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
		k8sDir, kubectlBin := resolveK8sDirAndKubectl()

		layers := append([]string{".", "infra", "migrate"}, discoverAddonLayers(t, k8sDir)...)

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
		k8sDir := resolveK8sFile(".")

		var matches []string
		for _, pattern := range []string{"*.yaml", filepath.Join("infra", "*.yaml"), filepath.Join("migrate", "*.yaml"), filepath.Join("addons", "*", "*.yaml")} {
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

	t.Run("git_sync_core_refs", testGitSyncCoreRefs)

	t.Run("csp_report_route", testCSPReportRoute)

	t.Run("addon_oauth_routing_and_secrets", testAddonOAuthRoutingAndSecrets)

	t.Run("default_tracing_config", testDefaultTracingConfig)

	t.Run("deployment_liveness_probes", testDeploymentLivenessProbes)

	t.Run("flux_notification_cross_references", testFluxNotificationCrossReferences)

	t.Run("db_migrate_layer_and_args", testDBMigrateLayerAndArgs)

	t.Run("fresh_deploy_and_wizard_rbac", testFreshDeployAndWizardRBAC)

	t.Run("bootstrap_manifest_hygiene", testBootstrapManifestHygiene)

	t.Run("hindsight_helmrelease_and_netpols", testHindsightHelmReleaseAndNetpols)

	t.Run("flux_operator_and_instance", testFluxOperatorAndInstance)

	t.Run("agentgateway_core_manifests", testAgentgatewayCoreManifests)
}

type k8sResourceKey struct {
	apiVersion string
	kind       string
	namespace  string
	name       string
}

func resolveK8sDirAndKubectl() (k8sDir, kubectlBin string) {
	wsRoot := resolveRunfilesRoot()
	k8sDir = "."
	if wsRoot != "" {
		k8sDir = filepath.Join(wsRoot, "k8s")
	}
	kubectlBin = os.Getenv("KUBECTL_BIN")
	if kubectlBin == "" {
		kubectlBin = "kubectl"
	} else if !filepath.IsAbs(kubectlBin) && wsRoot != "" {
		kubectlBin = filepath.Join(wsRoot, kubectlBin)
	}
	return k8sDir, kubectlBin
}

func testNoDuplicateResourcesAcrossLayers(t *testing.T) {
	t.Parallel()
	k8sDir, kubectlBin := resolveK8sDirAndKubectl()

	seen := make(map[k8sResourceKey]string)
	var duplicates []string

	layers := append([]string{"operators", "infra", "migrate", "."}, discoverAddonLayers(t, k8sDir)...)

	for _, layer := range layers {
		cmd := exec.CommandContext(t.Context(), kubectlBin, "kustomize", "--load-restrictor=LoadRestrictionsNone", ".")
		cmd.Dir = filepath.Join(k8sDir, layer)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "kubectl kustomize failed in %s\n%s", layer, string(out))

		for _, key := range decodeResourceKeys(t, layer, out) {
			if prev, exists := seen[key]; exists {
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

func testGitSyncCoreRefs(t *testing.T) {
	t.Parallel()
	k8sDir, kubectlBin := resolveK8sDirAndKubectl()

	layers := append([]string{"operators", "infra", "migrate", "."}, discoverAddonLayers(t, k8sDir)...)
	aerialCount := 0
	configCount := 0

	for _, layer := range layers {
		cmd := exec.CommandContext(t.Context(), kubectlBin, "kustomize", "--load-restrictor=LoadRestrictionsNone", ".")
		cmd.Dir = filepath.Join(k8sDir, layer)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "kubectl kustomize failed in %s\n%s", layer, string(out))

		dec := yaml.NewDecoder(bytes.NewReader(out))
		for {
			var doc any
			err := dec.Decode(&doc)
			if errors.Is(err, io.EOF) {
				break
			}
			require.NoError(t, err, "decode rendered YAML in layer %s", layer)
			a, c := assertGitSyncContainerRefs(t, layer, doc)
			aerialCount += a
			configCount += c
		}
	}

	require.Positive(t, aerialCount, "expected at least one git-sync-aerial container in rendered manifests")
	require.Positive(t, configCount, "expected at least one git-sync-aerial-config container in rendered manifests")
}

func assertGitSyncContainerRefs(t *testing.T, layer string, node any) (int, int) {
	t.Helper()
	aerialCount := 0
	configCount := 0

	switch v := node.(type) {
	case map[string]any:
		for _, field := range []string{"containers", "initContainers"} {
			if rawList, ok := v[field].([]any); ok {
				a, c := checkGitSyncContainerList(t, layer, rawList)
				aerialCount += a
				configCount += c
			}
		}
		for _, child := range v {
			a, c := assertGitSyncContainerRefs(t, layer, child)
			aerialCount += a
			configCount += c
		}
	case []any:
		for _, child := range v {
			a, c := assertGitSyncContainerRefs(t, layer, child)
			aerialCount += a
			configCount += c
		}
	}

	return aerialCount, configCount
}

func checkGitSyncContainerList(t *testing.T, layer string, rawList []any) (int, int) {
	t.Helper()
	aerialCount := 0
	configCount := 0
	for _, item := range rawList {
		a, c := checkGitSyncContainer(t, layer, item)
		aerialCount += a
		configCount += c
	}
	return aerialCount, configCount
}

func checkGitSyncContainer(t *testing.T, layer string, item any) (int, int) {
	t.Helper()
	cMap, ok := item.(map[string]any)
	if !ok {
		return 0, 0
	}
	name, _ := cMap["name"].(string)
	if name != "git-sync-aerial" && name != "git-sync-aerial-config" {
		return 0, 0
	}
	rawArgs, _ := cMap["args"].([]any)
	args := make([]string, 0, len(rawArgs))
	for _, a := range rawArgs {
		if s, ok := a.(string); ok {
			args = append(args, s)
		}
	}
	if name == "git-sync-aerial" {
		require.Contains(t, args, "--ref=${AERIAL_CORE_REF:=main}", "layer %s: git-sync-aerial must use parameterized ref", layer)
		require.NotContains(t, args, "--ref=main", "layer %s: git-sync-aerial must not hardcode --ref=main", layer)
		return 1, 0
	}
	require.Contains(t, args, "--ref=main", "layer %s: git-sync-aerial-config must keep --ref=main", layer)
	return 0, 1
}

func testCSPReportRoute(t *testing.T) {
	t.Parallel()
	gwPath := resolveK8sFile("gateways-and-networkpolicies.yaml")

	raw, err := os.ReadFile(gwPath)
	require.NoError(t, err, "read %s", gwPath)

	type httpRouteRule struct {
		Matches []struct {
			Path struct {
				Type  string `yaml:"type"`
				Value string `yaml:"value"`
			} `yaml:"path"`
		} `yaml:"matches"`
		BackendRefs []struct {
			Name string `yaml:"name"`
			Port int    `yaml:"port"`
		} `yaml:"backendRefs"`
	}
	type httpRouteDoc struct {
		Kind     string `yaml:"kind"`
		Metadata struct {
			Name string `yaml:"name"`
		} `yaml:"metadata"`
		Spec struct {
			Rules []httpRouteRule `yaml:"rules"`
		} `yaml:"spec"`
	}

	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var foundRoute bool
	for {
		var doc httpRouteDoc
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err, "decode %s", gwPath)
		if doc.Kind != "HTTPRoute" || doc.Metadata.Name != "aerial-lan-http-route" {
			continue
		}
		foundRoute = true

		cspIdx := -1
		catchAllIdx := -1
		for i, rule := range doc.Spec.Rules {
			for _, m := range rule.Matches {
				if m.Path.Value == "/_csp-report" {
					cspIdx = i
					require.Equal(t, "Exact", m.Path.Type, "/_csp-report match type")
					require.Len(t, rule.BackendRefs, 1, "/_csp-report backendRefs")
					require.Equal(t, "console", rule.BackendRefs[0].Name, "/_csp-report backend name")
					require.Equal(t, 8080, rule.BackendRefs[0].Port, "/_csp-report backend port")
				}
				if m.Path.Type == "PathPrefix" && m.Path.Value == "/" {
					catchAllIdx = i
				}
			}
		}
		require.GreaterOrEqual(t, cspIdx, 0, "aerial-lan-http-route must define /_csp-report rule")
		require.GreaterOrEqual(t, catchAllIdx, 0, "aerial-lan-http-route must define / catch-all rule")
		require.Less(t, cspIdx, catchAllIdx, "/_csp-report rule must precede / catch-all rule")
		require.Len(t, doc.Spec.Rules[catchAllIdx].BackendRefs, 1, "/ backendRefs")
		require.Equal(t, "console", doc.Spec.Rules[catchAllIdx].BackendRefs[0].Name, "/ backend name")
		require.Equal(t, 8080, doc.Spec.Rules[catchAllIdx].BackendRefs[0].Port, "/ backend port")
	}
	require.True(t, foundRoute, "HTTPRoute/aerial-lan-http-route not found in %s", gwPath)
}

func resolveK8sFile(rel string) string {
	wsRoot := resolveRunfilesRoot()
	if wsRoot != "" {
		return filepath.Join(wsRoot, "k8s", rel)
	}
	return rel
}

func testAddonOAuthRoutingAndSecrets(t *testing.T) {
	t.Parallel()
	t.Run("google_mcp_redirect_and_netpol", testGoogleMCPRedirectAndNetpol)
	t.Run("egress_proxy_oauth_secret", testEgressProxyOAuthSecret)
	t.Run("eri_secret_ha_token", testEriSecretHAToken)
	t.Run("egress_proxy_edge_gateway_netpol", testEgressProxyEdgeGatewayNetpol)
	t.Run("addon_oauth_and_webhook_httproutes", testAddonOAuthAndWebhookHTTPRoutes)
}

func testGoogleMCPRedirectAndNetpol(t *testing.T) {
	t.Parallel()
	path := resolveK8sFile(filepath.Join("addons", "google-mcp", "deployment.yaml"))
	raw, err := os.ReadFile(path)
	require.NoError(t, err, "read %s", path)

	type googleMCPNetpolRule struct {
		From []struct {
			PodSelector struct {
				MatchExpressions []struct {
					Key      string   `yaml:"key"`
					Operator string   `yaml:"operator"`
					Values   []string `yaml:"values"`
				} `yaml:"matchExpressions"`
			} `yaml:"podSelector"`
		} `yaml:"from"`
		Ports []struct {
			Port int `yaml:"port"`
		} `yaml:"ports"`
	}
	type docShape struct {
		Kind     string `yaml:"kind"`
		Metadata struct {
			Name string `yaml:"name"`
		} `yaml:"metadata"`
		Spec struct {
			Template struct {
				Spec struct {
					Containers []struct {
						Name string `yaml:"name"`
						Env  []struct {
							Name  string `yaml:"name"`
							Value string `yaml:"value"`
						} `yaml:"env"`
					} `yaml:"containers"`
				} `yaml:"spec"`
			} `yaml:"template"`
			Ingress []googleMCPNetpolRule `yaml:"ingress"`
		} `yaml:"spec"`
	}

	var foundDeploy, foundNetpol bool
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	for {
		var doc docShape
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err, "decode %s", path)
		if doc.Kind == "Deployment" && doc.Metadata.Name == "google-mcp" {
			foundDeploy = true
			require.Equal(t,
				"${GOOGLE_OAUTH_REDIRECT_URI:=http://localhost:30090/oauth2callback}",
				findContainerEnvValue(doc.Spec.Template.Spec.Containers, "google-mcp", "GOOGLE_OAUTH_REDIRECT_URI"),
			)
		}
		if doc.Kind == "NetworkPolicy" && doc.Metadata.Name == "google-mcp-ingress-netpol" {
			foundNetpol = true
			for _, app := range []string{"setup-wizard", "coven"} {
				allowed := false
				for _, rule := range doc.Spec.Ingress {
					if netpolRuleAllowsAppOnPort(rule.Ports, rule.From, 8000, app) {
						allowed = true
					}
				}
				require.True(t, allowed, "google-mcp-ingress-netpol must allow %s on port 8000", app)
			}
		}
	}
	require.True(t, foundDeploy, "Deployment/google-mcp not found")
	require.True(t, foundNetpol, "NetworkPolicy/google-mcp-ingress-netpol not found")
}

func findContainerEnvValue(
	containers []struct {
		Name string `yaml:"name"`
		Env  []struct {
			Name  string `yaml:"name"`
			Value string `yaml:"value"`
		} `yaml:"env"`
	},
	containerName, envName string,
) string {
	for _, c := range containers {
		if c.Name != containerName {
			continue
		}
		for _, e := range c.Env {
			if e.Name == envName {
				return e.Value
			}
		}
	}
	return ""
}

func netpolRuleAllowsAppOnPort(
	ports []struct {
		Port int `yaml:"port"`
	},
	from []struct {
		PodSelector struct {
			MatchExpressions []struct {
				Key      string   `yaml:"key"`
				Operator string   `yaml:"operator"`
				Values   []string `yaml:"values"`
			} `yaml:"matchExpressions"`
		} `yaml:"podSelector"`
	},
	targetPort int,
	targetApp string,
) bool {
	hasPort := false
	for _, p := range ports {
		if p.Port == targetPort {
			hasPort = true
			break
		}
	}
	if !hasPort {
		return false
	}
	for _, f := range from {
		for _, expr := range f.PodSelector.MatchExpressions {
			if expr.Key == "app.kubernetes.io/name" && expr.Operator == "In" && slices.Contains(expr.Values, targetApp) {
				return true
			}
		}
	}
	return false
}

func testEgressProxyOAuthSecret(t *testing.T) {
	t.Parallel()
	path := resolveK8sFile("core-services.yaml")
	raw, err := os.ReadFile(path)
	require.NoError(t, err, "read %s", path)

	type docShape struct {
		Kind     string `yaml:"kind"`
		Metadata struct {
			Name      string `yaml:"name"`
			Namespace string `yaml:"namespace"`
		} `yaml:"metadata"`
		Spec struct {
			RefreshInterval string `yaml:"refreshInterval"`
			SecretStoreRef  struct {
				Kind string `yaml:"kind"`
				Name string `yaml:"name"`
			} `yaml:"secretStoreRef"`
			Target struct {
				CreationPolicy string `yaml:"creationPolicy"`
				Name           string `yaml:"name"`
			} `yaml:"target"`
			DataFrom []struct {
				Find struct {
					Name struct {
						Regexp string `yaml:"regexp"`
					} `yaml:"name"`
				} `yaml:"find"`
			} `yaml:"dataFrom"`
			Template struct {
				Spec struct {
					Containers []struct {
						Name    string `yaml:"name"`
						EnvFrom []struct {
							SecretRef struct {
								Name     string `yaml:"name"`
								Optional bool   `yaml:"optional"`
							} `yaml:"secretRef"`
						} `yaml:"envFrom"`
					} `yaml:"containers"`
				} `yaml:"spec"`
			} `yaml:"template"`
		} `yaml:"spec"`
	}

	var foundExtSecret, foundDeploy bool
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	for {
		var doc docShape
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err, "decode %s", path)
		if doc.Kind == "ExternalSecret" && doc.Metadata.Name == "egress-proxy-oauth-secret" {
			foundExtSecret = true
			require.Equal(t, "default", doc.Metadata.Namespace)
			require.Equal(t, "15m", doc.Spec.RefreshInterval)
			require.Equal(t, "SecretStore", doc.Spec.SecretStoreRef.Kind)
			require.Equal(t, "infisical", doc.Spec.SecretStoreRef.Name)
			require.Equal(t, "Owner", doc.Spec.Target.CreationPolicy)
			require.Equal(t, "egress-proxy-oauth-secret", doc.Spec.Target.Name)
			require.Len(t, doc.Spec.DataFrom, 1)
			require.Equal(t, "^(OAUTH_TOKEN_ENCRYPTION_KEY|X_OAUTH_CLIENT_SECRET|CLOUDFLARE_MCP_TOKEN)$", doc.Spec.DataFrom[0].Find.Name.Regexp)
		}
		if doc.Kind == "Deployment" && doc.Metadata.Name == "egress-proxy" {
			foundDeploy = true
			oauthIdx, legacyIdx := -1, -1
			for _, c := range doc.Spec.Template.Spec.Containers {
				if c.Name != "egress-proxy" {
					continue
				}
				for i, ef := range c.EnvFrom {
					if ef.SecretRef.Name == "egress-proxy-oauth-secret" {
						oauthIdx = i
						require.True(t, ef.SecretRef.Optional, "egress-proxy-oauth-secret must be optional")
					}
					if ef.SecretRef.Name == "egress-proxy-secret" {
						legacyIdx = i
						require.True(t, ef.SecretRef.Optional, "egress-proxy-secret must be optional")
					}
				}
			}
			require.GreaterOrEqual(t, oauthIdx, 0, "egress-proxy must mount egress-proxy-oauth-secret")
			require.GreaterOrEqual(t, legacyIdx, 0, "egress-proxy must mount egress-proxy-secret")
			require.Less(t, oauthIdx, legacyIdx, "egress-proxy-oauth-secret must precede egress-proxy-secret")
		}
	}
	require.True(t, foundExtSecret, "ExternalSecret/egress-proxy-oauth-secret not found")
	require.True(t, foundDeploy, "Deployment/egress-proxy not found")
}

func testEriSecretHAToken(t *testing.T) {
	t.Parallel()
	type extSecretDoc struct {
		Kind     string `yaml:"kind"`
		Metadata struct {
			Name      string `yaml:"name"`
			Namespace string `yaml:"namespace"`
		} `yaml:"metadata"`
		Spec struct {
			DataFrom []struct {
				Find struct {
					Name struct {
						Regexp string `yaml:"regexp"`
					} `yaml:"name"`
				} `yaml:"find"`
			} `yaml:"dataFrom"`
		} `yaml:"spec"`
	}
	for _, doc := range decodeYAMLDocs[extSecretDoc](t, "operators-and-storage.yaml") {
		if doc.Kind != "ExternalSecret" || doc.Metadata.Name != "eri-secret" {
			continue
		}
		require.Equal(t, "default", doc.Metadata.Namespace)
		require.Len(t, doc.Spec.DataFrom, 1)
		re, err := regexp.Compile(doc.Spec.DataFrom[0].Find.Name.Regexp)
		require.NoError(t, err, "compile eri-secret regexp")
		require.True(t, re.MatchString("HA_TOKEN"), "eri-secret regexp must match HA_TOKEN")
		require.False(t, re.MatchString("GITHUB_PAT"), "eri-secret regexp must not match GITHUB_PAT")
		return
	}
	require.Fail(t, "ExternalSecret/eri-secret not found")
}

type netpolEgressRule struct {
	To []struct {
		PodSelector struct {
			MatchLabels      map[string]string `yaml:"matchLabels"`
			MatchExpressions []struct {
				Key      string   `yaml:"key"`
				Operator string   `yaml:"operator"`
				Values   []string `yaml:"values"`
			} `yaml:"matchExpressions"`
		} `yaml:"podSelector"`
	} `yaml:"to"`
	Ports []struct {
		Port     int    `yaml:"port"`
		Protocol string `yaml:"protocol"`
	} `yaml:"ports"`
}

func egressPermitsAppOnPort(rules []netpolEgressRule, appName string, port int) bool {
	for _, rule := range rules {
		portOK := len(rule.Ports) == 0
		for _, p := range rule.Ports {
			if p.Port == port {
				portOK = true
				break
			}
		}
		if !portOK {
			continue
		}
		for _, to := range rule.To {
			if to.PodSelector.MatchLabels["app.kubernetes.io/name"] == appName {
				return true
			}
			for _, expr := range to.PodSelector.MatchExpressions {
				if expr.Key == "app.kubernetes.io/name" && expr.Operator == "In" && slices.Contains(expr.Values, appName) {
					return true
				}
			}
		}
	}
	return false
}

func testEgressProxyEdgeGatewayNetpol(t *testing.T) {
	t.Parallel()
	path := resolveK8sFile("gateways-and-networkpolicies.yaml")
	raw, err := os.ReadFile(path)
	require.NoError(t, err, "read %s", path)

	type netpolDoc struct {
		Kind     string `yaml:"kind"`
		Metadata struct {
			Name string `yaml:"name"`
		} `yaml:"metadata"`
		Spec struct {
			Ingress []struct {
				From []struct {
					PodSelector struct {
						MatchLabels map[string]string `yaml:"matchLabels"`
					} `yaml:"podSelector"`
				} `yaml:"from"`
				Ports []struct {
					Port int `yaml:"port"`
				} `yaml:"ports"`
			} `yaml:"ingress"`
			Egress []netpolEgressRule `yaml:"egress"`
		} `yaml:"spec"`
	}

	var foundIngress, foundEdgeEgress bool
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	for {
		var doc netpolDoc
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err, "decode %s", path)
		if doc.Kind != "NetworkPolicy" {
			continue
		}
		switch doc.Metadata.Name {
		case "egress-proxy-ingress-netpol":
			foundIngress = true
			var hasLan, hasEdge, hasWizard bool
			for _, rule := range doc.Spec.Ingress {
				lan, edge, wizard := checkPort4032Sources(rule.Ports, rule.From)
				hasLan = hasLan || lan
				hasEdge = hasEdge || edge
				hasWizard = hasWizard || wizard
			}
			require.True(t, hasLan, "egress-proxy-ingress-netpol must allow lan-gateway on 4032")
			require.True(t, hasEdge, "egress-proxy-ingress-netpol must allow edge-gateway on 4032")
			require.True(t, hasWizard, "egress-proxy-ingress-netpol must allow setup-wizard on 4032")
		case "edge-gateway-netpol":
			foundEdgeEgress = true
			require.True(t, egressPermitsAppOnPort(doc.Spec.Egress, "egress-proxy", 4032),
				"edge-gateway-netpol must allow egress to app.kubernetes.io/name=egress-proxy on 4032")
			assertEdgeGatewaySetupWizardEgress(t, doc.Spec.Egress)
		}
	}
	require.True(t, foundIngress, "NetworkPolicy/egress-proxy-ingress-netpol not found")
	require.True(t, foundEdgeEgress, "NetworkPolicy/edge-gateway-netpol not found")
}

func checkPort4032Sources(
	ports []struct {
		Port int `yaml:"port"`
	},
	from []struct {
		PodSelector struct {
			MatchLabels map[string]string `yaml:"matchLabels"`
		} `yaml:"podSelector"`
	},
) (hasLan, hasEdge, hasWizard bool) {
	hasPort := false
	for _, p := range ports {
		if p.Port == 4032 {
			hasPort = true
			break
		}
	}
	if !hasPort {
		return false, false, false
	}
	for _, f := range from {
		switch f.PodSelector.MatchLabels["gateway.networking.k8s.io/gateway-name"] {
		case "lan-gateway":
			hasLan = true
		case "edge-gateway":
			hasEdge = true
		}
		if f.PodSelector.MatchLabels["app.kubernetes.io/name"] == "setup-wizard" {
			hasWizard = true
		}
	}
	return hasLan, hasEdge, hasWizard
}

func testAddonOAuthAndWebhookHTTPRoutes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		relPath     string
		routeName   string
		gatewayName string
		sectionName string
		pathType    string
		pathValue   string
		backendName string
		backendPort int
	}{
		{
			name:        "tailscale_funnel_oauth_route",
			relPath:     filepath.Join("addons", "tailscale-funnel", "httproute.yaml"),
			routeName:   "tailscale-funnel-webhooks",
			gatewayName: "edge-gateway",
			sectionName: "http-edge",
			pathType:    "PathPrefix",
			pathValue:   "/oauth/",
			backendName: "egress-proxy",
			backendPort: 4032,
		},
		{
			name:        "tailscale_funnel_google_oauth_callback_route",
			relPath:     filepath.Join("addons", "tailscale-funnel", "httproute.yaml"),
			routeName:   "tailscale-funnel-webhooks",
			gatewayName: "edge-gateway",
			sectionName: "http-edge",
			pathType:    "Exact",
			pathValue:   "/oauth2callback",
			backendName: "setup-wizard",
			backendPort: 8090,
		},
		{
			name:        "prospera_twilio_webhook_route",
			relPath:     filepath.Join("addons", "prospera", "httproute.yaml"),
			routeName:   "prospera-webhooks",
			gatewayName: "edge-gateway",
			sectionName: "http-edge",
			pathType:    "PathPrefix",
			pathValue:   "/api/webhooks/twilio",
			backendName: "prospera",
			backendPort: 8080,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertHTTPRouteMatch(t, tc.relPath, tc.routeName, tc.gatewayName, tc.sectionName, tc.pathType, tc.pathValue, tc.backendName, tc.backendPort)
		})
	}
}

func testDefaultTracingConfig(t *testing.T) {
	t.Parallel()
	path := resolveK8sFile("observability-and-mcp.yaml")
	raw, err := os.ReadFile(path)
	require.NoError(t, err, "read %s", path)

	type configMapDoc struct {
		APIVersion string `yaml:"apiVersion"`
		Kind       string `yaml:"kind"`
		Metadata   struct {
			Name      string `yaml:"name"`
			Namespace string `yaml:"namespace"`
		} `yaml:"metadata"`
		Data map[string]string `yaml:"data"`
	}
	type tracingYAML struct {
		Enabled        bool    `yaml:"enabled"`
		Endpoint       string  `yaml:"endpoint"`
		SampleRatio    float64 `yaml:"sample_ratio"`
		Stack          string  `yaml:"stack"`
		CaptureContent *bool   `yaml:"capture_content"`
	}

	var found bool
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	for {
		var doc configMapDoc
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err, "decode %s", path)
		if doc.Kind != "ConfigMap" || doc.Metadata.Name != "tracing-config" {
			continue
		}
		found = true
		require.Equal(t, "v1", doc.APIVersion)
		require.Equal(t, "default", doc.Metadata.Namespace)

		payload, ok := doc.Data["tracing.yaml"]
		require.True(t, ok, "ConfigMap/tracing-config must define data[tracing.yaml]")

		var cfg tracingYAML
		require.NoError(t, yaml.Unmarshal([]byte(payload), &cfg), "parse tracing.yaml")
		require.True(t, cfg.Enabled, "tracing.yaml enabled must be true")
		require.Contains(t, cfg.Endpoint, "otel-collector", "tracing.yaml endpoint must point to otel-collector")
		require.Greater(t, cfg.SampleRatio, 0.0, "tracing.yaml sample_ratio must be > 0")
		require.LessOrEqual(t, cfg.SampleRatio, 1.0, "tracing.yaml sample_ratio must be <= 1")
		require.Equal(t, "aerial", cfg.Stack)
		require.NotNil(t, cfg.CaptureContent, "tracing.yaml capture_content must be explicitly set")
		require.False(t, *cfg.CaptureContent, "tracing.yaml capture_content must default to false")
	}
	require.True(t, found, "ConfigMap/tracing-config not found in %s", path)
}

func testDeploymentLivenessProbes(t *testing.T) {
	t.Parallel()

	type probeSpec struct {
		TimeoutSeconds   int `yaml:"timeoutSeconds"`
		FailureThreshold int `yaml:"failureThreshold"`
	}
	type containerSpec struct {
		Name          string     `yaml:"name"`
		LivenessProbe *probeSpec `yaml:"livenessProbe"`
	}
	type deploymentDoc struct {
		Kind     string `yaml:"kind"`
		Metadata struct {
			Name string `yaml:"name"`
		} `yaml:"metadata"`
		Spec struct {
			Template struct {
				Spec struct {
					Containers []containerSpec `yaml:"containers"`
				} `yaml:"spec"`
			} `yaml:"template"`
		} `yaml:"spec"`
	}

	files := []string{
		"core-services.yaml",
		"observability-and-mcp.yaml",
		filepath.Join("bootstrap", "setup-wizard.yaml"),
	}

	for _, relPath := range files {
		t.Run(relPath, func(t *testing.T) {
			t.Parallel()
			path := resolveK8sFile(relPath)
			raw, err := os.ReadFile(path)
			require.NoError(t, err, "read %s", path)

			var probeCount int
			dec := yaml.NewDecoder(bytes.NewReader(raw))
			for {
				var doc deploymentDoc
				err := dec.Decode(&doc)
				if errors.Is(err, io.EOF) {
					break
				}
				require.NoError(t, err, "decode %s", path)
				if doc.Kind != "Deployment" {
					continue
				}
				for _, c := range doc.Spec.Template.Spec.Containers {
					if c.LivenessProbe == nil {
						continue
					}
					probeCount++
					require.GreaterOrEqual(
						t,
						c.LivenessProbe.TimeoutSeconds,
						5,
						"%s Deployment/%s container %s livenessProbe.timeoutSeconds must be >= 5",
						relPath,
						doc.Metadata.Name,
						c.Name,
					)
					require.GreaterOrEqual(
						t,
						c.LivenessProbe.FailureThreshold,
						5,
						"%s Deployment/%s container %s livenessProbe.failureThreshold must be >= 5",
						relPath,
						doc.Metadata.Name,
						c.Name,
					)
				}
			}
			require.Positive(t, probeCount, "expected at least one Deployment livenessProbe in %s", relPath)
		})
	}
}

func testFluxNotificationCrossReferences(t *testing.T) {
	t.Parallel()

	type k8sDoc struct {
		Kind     string `yaml:"kind"`
		Metadata struct {
			Name      string `yaml:"name"`
			Namespace string `yaml:"namespace"`
		} `yaml:"metadata"`
		Spec struct {
			Address     string `yaml:"address"`
			ProviderRef struct {
				Name string `yaml:"name"`
			} `yaml:"providerRef"`
		} `yaml:"spec"`
	}
	type alertRef struct {
		namespace   string
		name        string
		providerRef string
	}

	path := resolveK8sFile("core-services.yaml")
	raw, err := os.ReadFile(path)
	require.NoError(t, err, "read %s", path)

	services := make(map[string]bool)
	providers := make(map[string]string)
	var alerts []alertRef

	dec := yaml.NewDecoder(bytes.NewReader(raw))
	for {
		var doc k8sDoc
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err, "decode %s", path)

		key := doc.Metadata.Namespace + "/" + doc.Metadata.Name
		switch doc.Kind {
		case "Service":
			services[key] = true
		case "Provider":
			providers[key] = doc.Spec.Address
		case "Alert":
			alerts = append(alerts, alertRef{
				namespace:   doc.Metadata.Namespace,
				name:        doc.Metadata.Name,
				providerRef: doc.Spec.ProviderRef.Name,
			})
		}
	}

	require.NotEmpty(t, alerts, "expected at least one Flux Alert in %s", path)
	for _, a := range alerts {
		providerKey := a.namespace + "/" + a.providerRef
		_, ok := providers[providerKey]
		require.True(t, ok, "Alert %s/%s providerRef %q must resolve to a Provider in namespace %s", a.namespace, a.name, a.providerRef, a.namespace)
	}
	for providerKey, addr := range providers {
		u, err := url.Parse(addr)
		require.NoError(t, err, "Provider %s address %q must be a valid URL", providerKey, addr)
		if host, ok := strings.CutSuffix(u.Hostname(), ".svc.cluster.local"); ok {
			parts := strings.Split(host, ".")
			require.Len(t, parts, 2, "Provider %s cluster-local host %q must be <service>.<namespace>", providerKey, u.Hostname())
			svcKey := parts[1] + "/" + parts[0]
			require.True(t, services[svcKey], "Provider %s target service %s not found in %s", providerKey, svcKey, path)
		}
	}
}

func testDBMigrateLayerAndArgs(t *testing.T) {
	t.Parallel()

	type jobDoc struct {
		APIVersion string `yaml:"apiVersion"`
		Kind       string `yaml:"kind"`
		Metadata   struct {
			Name        string            `yaml:"name"`
			Namespace   string            `yaml:"namespace"`
			Annotations map[string]string `yaml:"annotations"`
		} `yaml:"metadata"`
		Spec struct {
			Template struct {
				Spec struct {
					Containers []struct {
						Name string   `yaml:"name"`
						Args []string `yaml:"args"`
					} `yaml:"containers"`
				} `yaml:"spec"`
			} `yaml:"template"`
		} `yaml:"spec"`
	}

	for _, doc := range decodeYAMLDocs[jobDoc](t, "core-services.yaml") {
		require.False(t, doc.Kind == "Job" && doc.Metadata.Name == "db-migrate", "Job/db-migrate must not be defined in k8s/core-services.yaml")
	}
	var foundJob bool
	for _, doc := range decodeYAMLDocs[jobDoc](t, filepath.Join("migrate", "db-migrate.yaml")) {
		if doc.Kind != "Job" || doc.Metadata.Name != "db-migrate" {
			continue
		}
		foundJob = true
		require.Equal(t, "batch/v1", doc.APIVersion)
		require.Equal(t, "enabled", doc.Metadata.Annotations["kustomize.toolkit.fluxcd.io/force"])
		require.NotEmpty(t, doc.Spec.Template.Spec.Containers)
		for _, c := range doc.Spec.Template.Spec.Containers {
			require.NotContains(t, c.Args, "--allow-dirty", "Job/db-migrate container %s must not pass --allow-dirty", c.Name)
		}
	}
	require.True(t, foundJob, "Job/db-migrate must be defined in k8s/migrate/db-migrate.yaml")
}

func decodeYAMLDocs[T any](t *testing.T, rel string) []T {
	t.Helper()
	path := resolveK8sFile(rel)
	raw, err := os.ReadFile(path)
	require.NoError(t, err, "read %s", path)

	var docs []T
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	for {
		var doc T
		decErr := dec.Decode(&doc)
		if errors.Is(decErr, io.EOF) {
			break
		}
		require.NoError(t, decErr, "decode %s", path)
		docs = append(docs, doc)
	}
	return docs
}

type freshDeployContainerDoc struct {
	Name string `yaml:"name"`
	Env  []struct {
		Name  string `yaml:"name"`
		Value string `yaml:"value"`
	} `yaml:"env"`
	EnvFrom []struct {
		SecretRef struct {
			Name     string `yaml:"name"`
			Optional bool   `yaml:"optional"`
		} `yaml:"secretRef"`
	} `yaml:"envFrom"`
}

type freshDeployDoc struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Spec struct {
		Template struct {
			Spec struct {
				Containers []freshDeployContainerDoc `yaml:"containers"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
	Rules []struct {
		APIGroups     []string `yaml:"apiGroups"`
		Resources     []string `yaml:"resources"`
		ResourceNames []string `yaml:"resourceNames"`
		Verbs         []string `yaml:"verbs"`
	} `yaml:"rules"`
}

func testFreshDeployAndWizardRBAC(t *testing.T) {
	t.Parallel()
	coreDocs := decodeYAMLDocs[freshDeployDoc](t, "core-services.yaml")
	assertGitSyncAppIDDefaults(t)
	assertCovenOptionalSecret(t, coreDocs)
	assertWizardExternalSecretsRBAC(t, coreDocs)
}

func assertGitSyncAppIDDefaults(t *testing.T) {
	t.Helper()
	gitSyncDocs := decodeYAMLDocs[freshDeployDoc](t, "git-sync-daemonset.yaml")
	checked := map[string]bool{}
	for _, doc := range gitSyncDocs {
		if doc.Kind != "DaemonSet" || doc.Metadata.Name != "git-sync-node" {
			continue
		}
		for _, c := range doc.Spec.Template.Spec.Containers {
			if c.Name != "git-sync-aerial" && c.Name != "git-sync-aerial-config" {
				continue
			}
			checked[c.Name] = true
			envMap := make(map[string]string, len(c.Env))
			for _, e := range c.Env {
				envMap[e.Name] = e.Value
			}
			require.Equal(t, `${quote:="}${GITHUB_APP_ID:=0}${quote:="}`, envMap["GITSYNC_GITHUB_APP_APPLICATION_ID"], "container %s must default GITHUB_APP_ID to 0", c.Name)
			require.Equal(t, `${quote:="}${GITHUB_APP_INSTALLATION_ID:=0}${quote:="}`, envMap["GITSYNC_GITHUB_APP_INSTALLATION_ID"], "container %s must default GITHUB_APP_INSTALLATION_ID to 0", c.Name)
		}
	}
	require.True(t, checked["git-sync-aerial"], "git-sync-aerial container not found")
	require.True(t, checked["git-sync-aerial-config"], "git-sync-aerial-config container not found")
}

func assertCovenOptionalSecret(t *testing.T, coreDocs []freshDeployDoc) {
	t.Helper()
	for _, doc := range coreDocs {
		if doc.Kind != "Deployment" || doc.Metadata.Name != "coven" {
			continue
		}
		for _, c := range doc.Spec.Template.Spec.Containers {
			if c.Name != "coven" {
				continue
			}
			envMap := make(map[string]string, len(c.Env))
			for _, e := range c.Env {
				envMap[e.Name] = e.Value
			}
			require.Equal(t, `${quote:="}${GITHUB_APP_ID:=}${quote:="}`, envMap["GITHUB_APP_ID"], "coven must wire GITHUB_APP_ID via Flux postBuild substitution")
			require.Equal(t, `${quote:="}${GITHUB_APP_INSTALLATION_ID:=}${quote:="}`, envMap["GITHUB_APP_INSTALLATION_ID"], "coven must wire GITHUB_APP_INSTALLATION_ID via Flux postBuild substitution")
			for _, ef := range c.EnvFrom {
				if ef.SecretRef.Name == "coven-secret" {
					require.True(t, ef.SecretRef.Optional, "coven envFrom secretRef coven-secret must be optional: true")
					return
				}
			}
		}
	}
	require.Fail(t, "coven-secret envFrom entry not found on Deployment/coven")
}

func extractWizardExternalSecrets(t *testing.T, rel string, docs []freshDeployDoc) []string {
	t.Helper()
	for _, doc := range docs {
		if doc.Kind != "Role" || doc.Metadata.Name != "setup-wizard" || doc.Metadata.Namespace != "default" {
			continue
		}
		for _, r := range doc.Rules {
			if slices.Equal(r.APIGroups, []string{""}) && slices.Equal(r.Resources, []string{"secrets"}) {
				require.NotContains(t, r.ResourceNames, "github-app-auth", "%s Role/setup-wizard must not grant default-namespace access to github-app-auth", rel)
			}
			if slices.Equal(r.APIGroups, []string{"external-secrets.io"}) && slices.Equal(r.Resources, []string{"externalsecrets"}) {
				require.Equal(t, []string{"get", "patch"}, r.Verbs, "%s Role/setup-wizard externalsecrets verbs", rel)
				return r.ResourceNames
			}
		}
	}
	require.Fail(t, "Role/setup-wizard externalsecrets rule not found", "file=%s", rel)
	return nil
}

func assertWizardExternalSecretsRBAC(t *testing.T, coreDocs []freshDeployDoc) {
	t.Helper()
	wantExternalSecrets := []string{
		"tailscale-funnel-secret",
		"cloudflared-secret",
		"egress-proxy-oauth-secret",
		"eri-secret",
		"synapse-secret",
		"git-sync-secret",
		"coven-secret",
		"vanadis-secret",
		"discord-mcp-secret",
		"setup-wizard-github-app",
		"shared-secrets",
		"google-mcp-secret",
		"bsky-mcp-secret",
		"prospera-secret",
	}

	bootstrapRel := filepath.Join("bootstrap", "setup-wizard.yaml")
	bootstrapDocs := decodeYAMLDocs[freshDeployDoc](t, bootstrapRel)
	bootstrapNames := extractWizardExternalSecrets(t, bootstrapRel, bootstrapDocs)
	coreNames := extractWizardExternalSecrets(t, "core-services.yaml", coreDocs)

	require.Equal(t, wantExternalSecrets, bootstrapNames, "bootstrap Role/setup-wizard externalsecrets resourceNames")
	require.Equal(t, bootstrapNames, coreNames, "core Role/setup-wizard externalsecrets resourceNames must match bootstrap")

	for _, pair := range []struct {
		rel  string
		docs []freshDeployDoc
	}{
		{rel: bootstrapRel, docs: bootstrapDocs},
		{rel: "core-services.yaml", docs: coreDocs},
	} {
		foundPatch := false
		for _, doc := range pair.docs {
			if doc.Kind != "Role" || doc.Metadata.Name != "setup-wizard" || doc.Metadata.Namespace != "default" {
				continue
			}
			for _, r := range doc.Rules {
				if slices.Equal(r.APIGroups, []string{"restate.dev"}) && slices.Equal(r.Resources, []string{"restatedeployments"}) && slices.Equal(r.Verbs, []string{"patch"}) {
					require.Equal(t, []string{"eri-restate"}, r.ResourceNames, "%s Role/setup-wizard restatedeployments patch resourceNames", pair.rel)
					foundPatch = true
				}
			}
		}
		require.True(t, foundPatch, "%s Role/setup-wizard must grant patch on restatedeployments/eri-restate", pair.rel)
	}
}

type bootstrapHygieneDoc struct {
	Kind     string
	Metadata struct{ Name string }
	Spec     struct {
		PostBuild struct {
			SubstituteFrom []struct {
				Kind, Name string
				Optional   bool
			} `yaml:"substituteFrom"`
		} `yaml:"postBuild"`
		Template struct {
			Spec struct {
				Containers []struct {
					Name           string
					ReadinessProbe map[string]any `yaml:"readinessProbe"`
					LivenessProbe  map[string]any `yaml:"livenessProbe"`
				}
				Volumes []struct {
					Name  string
					Image map[string]string
				}
			}
		}
	}
}

func testBootstrapManifestHygiene(t *testing.T) {
	t.Parallel()
	pinIdx, tagsIdx := -1, -1
	for _, d := range decodeYAMLDocs[bootstrapHygieneDoc](t, filepath.Join("bootstrap", "preboot-flux.yaml")) {
		if d.Kind != "Kustomization" || d.Metadata.Name != "aerial-infra" {
			continue
		}
		for i, ref := range d.Spec.PostBuild.SubstituteFrom {
			if ref.Kind == "ConfigMap" && ref.Name == "aerial-core-pin" {
				pinIdx = i
				require.True(t, ref.Optional, "aerial-infra aerial-core-pin must be optional")
			}
			if ref.Kind == "ConfigMap" && ref.Name == "aerial-image-tags" {
				tagsIdx = i
			}
		}
	}
	require.True(t, pinIdx >= 0 && tagsIdx > pinIdx, "aerial-core-pin must precede aerial-image-tags in aerial-infra")
	br, bl, harness := extractWizardProbes(t, filepath.Join("bootstrap", "setup-wizard.yaml"), true)
	cr, cl, coreHarness := extractWizardProbes(t, "core-services.yaml", false)
	require.Equal(t, cr, br, "setup-wizard readinessProbe parity")
	require.Equal(t, cl, bl, "setup-wizard livenessProbe parity")
	require.Equal(t, 4, harness, "expected 4 aerial-harness-* ImageVolumes in bootstrap/setup-wizard.yaml")
	require.Equal(t, 4, coreHarness, "expected 4 aerial-harness-* ImageVolumes in core-services.yaml")
	gwRaw, err := os.ReadFile(resolveK8sFile("gateways-and-networkpolicies.yaml"))
	require.NoError(t, err)
	require.NotContains(t, string(gwRaw), "SETUP_WIZARD_TOKEN")
	require.Contains(t, string(gwRaw), "guard.Middleware")
	for _, rel := range []string{"infra/infisical.yaml", "migrate/db-migrate.yaml", "git-sync-daemonset.yaml", "agent-rbac.yaml", "core-services.yaml", "addons/prospera/rbac.yaml"} {
		raw, err := os.ReadFile(resolveK8sFile(rel))
		require.NoError(t, err, "read %s", rel)
		require.NotContains(t, string(raw), "ghcr-creds", "%s must not reference ghcr-creds", rel)
	}
}

func extractWizardProbes(t *testing.T, rel string, checkIfNotPresent bool) (r, l map[string]any, harness int) {
	t.Helper()
	for _, d := range decodeYAMLDocs[bootstrapHygieneDoc](t, rel) {
		if d.Kind != "Deployment" || d.Metadata.Name != "setup-wizard" {
			continue
		}
		for _, c := range d.Spec.Template.Spec.Containers {
			if c.Name == "setup-wizard" {
				r, l = c.ReadinessProbe, c.LivenessProbe
			}
		}
		for _, v := range d.Spec.Template.Spec.Volumes {
			if !strings.Contains(v.Image["reference"], "aerial-harness-") {
				continue
			}
			harness++
			if checkIfNotPresent {
				require.Equal(t, "IfNotPresent", v.Image["pullPolicy"], "%s volume %s", rel, v.Name)
			}
		}
	}
	require.NotNil(t, r, "%s setup-wizard readinessProbe", rel)
	require.NotNil(t, l, "%s setup-wizard livenessProbe", rel)
	return r, l, harness
}
