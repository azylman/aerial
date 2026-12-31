package k8s_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

type httpRouteDoc struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		ParentRefs []struct {
			Name        string `yaml:"name"`
			SectionName string `yaml:"sectionName"`
		} `yaml:"parentRefs"`
		Rules []httpRouteRule `yaml:"rules"`
	} `yaml:"spec"`
}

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

func assertEdgeGatewaySetupWizardEgress(t *testing.T, rules []netpolEgressRule) {
	t.Helper()
	var allowed bool
	for _, rule := range rules {
		if !ruleTargetsApp(rule, "setup-wizard") {
			continue
		}
		require.Len(t, rule.Ports, 1, "edge-gateway-netpol setup-wizard egress must be restricted to port 8090")
		require.Equal(t, 8090, rule.Ports[0].Port)
		require.Equal(t, "TCP", rule.Ports[0].Protocol)
		allowed = true
	}
	require.True(t, allowed, "edge-gateway-netpol must allow egress to app.kubernetes.io/name=setup-wizard on TCP 8090")
}

func ruleTargetsApp(rule netpolEgressRule, appName string) bool {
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
	return false
}

func assertHTTPRouteMatch(t *testing.T, relPath, routeName, gatewayName, sectionName, pathType, pathValue, backendName string, backendPort int) {
	t.Helper()
	path := resolveK8sFile(relPath)
	raw, err := os.ReadFile(path)
	require.NoError(t, err, "read %s", path)

	var doc httpRouteDoc
	require.NoError(t, yaml.Unmarshal(raw, &doc), "decode %s", path)
	require.Equal(t, "HTTPRoute", doc.Kind)
	require.Equal(t, routeName, doc.Metadata.Name)
	require.Len(t, doc.Spec.ParentRefs, 1)
	require.Equal(t, gatewayName, doc.Spec.ParentRefs[0].Name)
	require.Equal(t, sectionName, doc.Spec.ParentRefs[0].SectionName)

	var matched bool
	for _, rule := range doc.Spec.Rules {
		if matchesHTTPRouteRule(t, rule, pathType, pathValue, backendName, backendPort) {
			matched = true
		}
	}
	require.True(t, matched, "expected %s %s rule in %s", pathType, pathValue, relPath)
}

func matchesHTTPRouteRule(t *testing.T, rule httpRouteRule, pathType, pathValue, backendName string, backendPort int) bool {
	t.Helper()
	var matched bool
	for _, m := range rule.Matches {
		if backendName == "setup-wizard" && ruleHasBackend(rule, "setup-wizard") {
			require.Equal(t, "Exact", m.Path.Type, "setup-wizard route on edge-gateway must use Exact match")
			require.Equal(t, "/oauth2callback", m.Path.Value, "setup-wizard route on edge-gateway must only expose /oauth2callback")
		}
		if m.Path.Type == pathType && m.Path.Value == pathValue {
			require.Len(t, rule.BackendRefs, 1)
			require.Equal(t, backendName, rule.BackendRefs[0].Name)
			require.Equal(t, backendPort, rule.BackendRefs[0].Port)
			matched = true
		}
	}
	return matched
}

func ruleHasBackend(rule httpRouteRule, name string) bool {
	for _, b := range rule.BackendRefs {
		if b.Name == name {
			return true
		}
	}
	return false
}

func TestCloudflaredEdgeHTTPRoutes(t *testing.T) {
	t.Parallel()
	relPath := filepath.Join("addons", "cloudflared", "httproute.yaml")
	assertHTTPRouteMatch(t, relPath, "cloudflared-webhooks", "edge-gateway", "http-edge", "PathPrefix", "/oauth/", "egress-proxy", 4032)
	assertHTTPRouteMatch(t, relPath, "cloudflared-webhooks", "edge-gateway", "http-edge", "Exact", "/oauth2callback", "setup-wizard", 8090)
}
